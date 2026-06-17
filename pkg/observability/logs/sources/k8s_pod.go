package sources

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/lightmesh/lightmesh/pkg/observability/logs"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type K8sPodSource struct {
	BaseSource
	clientset *kubernetes.Clientset
	container string
	source    logs.LogSource
}

func NewK8sPodSource(clientset *kubernetes.Clientset, container string, source logs.LogSource) *K8sPodSource {
	name := "k8s-pod"
	if source == logs.SourceProxy {
		name = "k8s-proxy"
	} else if source == logs.SourceApp {
		name = "k8s-app"
	}
	return &K8sPodSource{
		BaseSource: BaseSource{name: name},
		clientset:  clientset,
		container:  container,
		source:     source,
	}
}

func (s *K8sPodSource) Fetch(ctx context.Context, opts FetchOptions) (logs.LogEntries, error) {
	pods, err := s.findPods(ctx, opts)
	if err != nil {
		return nil, err
	}

	var entries logs.LogEntries
	for _, pod := range pods {
		podEntries, err := s.fetchPodLogs(ctx, pod, opts)
		if err != nil {
			continue
		}
		entries = append(entries, podEntries...)
	}

	return entries, nil
}

func (s *K8sPodSource) Stream(ctx context.Context, opts FetchOptions) (<-chan *logs.LogEntry, error) {
	pods, err := s.findPods(ctx, opts)
	if err != nil {
		return nil, err
	}

	if len(pods) == 0 {
		return nil, fmt.Errorf("no pods found for service %s", opts.Service)
	}

	out := make(chan *logs.LogEntry, 100)

	for _, pod := range pods {
		go func(podName string) {
			defer func() {
				if r := recover(); r != nil {
				}
			}()
			s.streamPodLogs(ctx, podName, opts, out)
		}(pod.Name)
	}

	go func() {
		<-ctx.Done()
		close(out)
	}()

	return out, nil
}

func (s *K8sPodSource) findPods(ctx context.Context, opts FetchOptions) ([]corev1.Pod, error) {
	labelSelector := fmt.Sprintf("app=%s", opts.Service)
	if opts.Pod != "" {
		pod, err := s.clientset.CoreV1().Pods(opts.Namespace).Get(ctx, opts.Pod, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return []corev1.Pod{*pod}, nil
	}

	podList, err := s.clientset.CoreV1().Pods(opts.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil {
		return nil, err
	}

	return podList.Items, nil
}

func (s *K8sPodSource) fetchPodLogs(ctx context.Context, pod corev1.Pod, opts FetchOptions) (logs.LogEntries, error) {
	containerName := s.getContainerName(pod)
	if containerName == "" {
		return nil, fmt.Errorf("no suitable container found in pod %s", pod.Name)
	}

	logOptions := &corev1.PodLogOptions{
		Container: containerName,
	}

	if opts.Tail > 0 {
		tailLines := int64(opts.Tail)
		logOptions.TailLines = &tailLines
	}

	if opts.Since != "" {
		sinceDuration, err := time.ParseDuration(opts.Since)
		if err == nil {
			sinceSeconds := int64(sinceDuration.Seconds())
			logOptions.SinceSeconds = &sinceSeconds
		}
	}

	req := s.clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, logOptions)
	stream, err := req.Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	var entries logs.LogEntries
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		entry := s.parseLogLine(line, pod, opts.Service)
		if entry != nil {
			entries = append(entries, entry)
		}
	}

	return entries, nil
}

func (s *K8sPodSource) streamPodLogs(ctx context.Context, podName string, opts FetchOptions, out chan<- *logs.LogEntry) {
	containerName := s.container
	logOptions := &corev1.PodLogOptions{
		Container: containerName,
		Follow:    true,
	}

	if opts.Tail > 0 {
		tailLines := int64(opts.Tail)
		logOptions.TailLines = &tailLines
	}

	req := s.clientset.CoreV1().Pods(opts.Namespace).GetLogs(podName, logOptions)
	stream, err := req.Stream(ctx)
	if err != nil {
		return
	}
	defer stream.Close()

	pod, _ := s.clientset.CoreV1().Pods(opts.Namespace).Get(ctx, podName, metav1.GetOptions{})

	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}

		line := scanner.Text()
		entry := s.parseLogLine(line, *pod, opts.Service)
		if entry != nil {
			out <- entry
		}
	}
}

func (s *K8sPodSource) getContainerName(pod corev1.Pod) string {
	if s.container != "" {
		for _, c := range pod.Spec.Containers {
			if c.Name == s.container {
				return s.container
			}
		}
	}

	if s.source == logs.SourceProxy {
		for _, c := range pod.Spec.Containers {
			if strings.Contains(c.Name, "proxy") || strings.Contains(c.Name, "sidecar") || strings.Contains(c.Name, "envoy") {
				return c.Name
			}
		}
	} else if s.source == logs.SourceApp {
		if len(pod.Spec.Containers) > 0 {
			for _, c := range pod.Spec.Containers {
				if !strings.Contains(c.Name, "proxy") && !strings.Contains(c.Name, "sidecar") && !strings.Contains(c.Name, "envoy") {
					return c.Name
				}
			}
		}
	}

	if len(pod.Spec.Containers) > 0 {
		return pod.Spec.Containers[0].Name
	}

	return ""
}

func (s *K8sPodSource) parseLogLine(line string, pod corev1.Pod, service string) *logs.LogEntry {
	if line == "" {
		return nil
	}

	level := s.detectLogLevel(line)
	traceID, spanID := extractTraceIDs(line)

	entry := &logs.LogEntry{
		Timestamp: time.Now(),
		Level:     level,
		Service:   service,
		Namespace: pod.Namespace,
		Pod:       pod.Name,
		Source:    s.source,
		Message:   line,
		TraceID:   traceID,
		SpanID:    spanID,
		Labels: map[string]string{
			"container": s.getContainerName(pod),
		},
	}

	return entry
}

func (s *K8sPodSource) detectLogLevel(line string) logs.LogLevel {
	upperLine := strings.ToUpper(line)
	if strings.Contains(upperLine, "ERROR") || strings.Contains(upperLine, "ERR") || strings.Contains(upperLine, "FATAL") {
		return logs.LevelError
	}
	if strings.Contains(upperLine, "WARN") || strings.Contains(upperLine, "WARNING") {
		return logs.LevelWarn
	}
	if strings.Contains(upperLine, "DEBUG") {
		return logs.LevelDebug
	}
	if strings.Contains(upperLine, "TRACE") {
		return logs.LevelTrace
	}
	return logs.LevelInfo
}

func extractTraceIDs(line string) (string, string) {
	var traceID, spanID string

	if idx := strings.Index(line, "trace_id="); idx != -1 {
		rest := line[idx+len("trace_id="):]
		if end := strings.IndexAny(rest, " \t\n,"); end != -1 {
			traceID = rest[:end]
		} else {
			traceID = rest
		}
	}

	if idx := strings.Index(line, "span_id="); idx != -1 {
		rest := line[idx+len("span_id="):]
		if end := strings.IndexAny(rest, " \t\n,"); end != -1 {
			spanID = rest[:end]
		} else {
			spanID = rest
		}
	}

	return traceID, spanID
}
