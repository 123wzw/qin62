package k8s

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

type WaitOptions struct {
	Namespace string
	Timeout   time.Duration
	Interval  time.Duration
}

func (c *Client) WaitForPodsReady(opts *WaitOptions, selector string) error {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.Interval == 0 {
		opts.Interval = 5 * time.Second
	}

	deadline := time.Now().Add(opts.Timeout)

	return wait.PollUntilContextTimeout(
		context.Background(),
		opts.Interval,
		opts.Timeout,
		true,
		func(ctx context.Context) (bool, error) {
			pods, err := c.clientset.CoreV1().Pods(opts.Namespace).List(ctx, metav1.ListOptions{
				LabelSelector: selector,
			})
			if err != nil {
				return false, fmt.Errorf("failed to list pods: %w", err)
			}

			if len(pods.Items) == 0 {
				if time.Now().After(deadline.Add(-30 * time.Second)) {
					return false, fmt.Errorf("no pods found with selector %s", selector)
				}
				return false, nil
			}

			allReady := true
			for _, pod := range pods.Items {
				if !isPodReady(&pod) {
					allReady = false
					break
				}
			}

			return allReady, nil
		},
	)
}

func (c *Client) WaitForDeploymentReady(opts *WaitOptions, deploymentName string) error {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.Interval == 0 {
		opts.Interval = 5 * time.Second
	}

	return wait.PollUntilContextTimeout(
		context.Background(),
		opts.Interval,
		opts.Timeout,
		true,
		func(ctx context.Context) (bool, error) {
			deployment, err := c.clientset.AppsV1().Deployments(opts.Namespace).Get(ctx, deploymentName, metav1.GetOptions{})
			if err != nil {
				return false, fmt.Errorf("failed to get deployment: %w", err)
			}

			if deployment.Status.ObservedGeneration != deployment.Generation {
				return false, nil
			}

			if deployment.Status.UpdatedReplicas != *deployment.Spec.Replicas {
				return false, nil
			}

			if deployment.Status.ReadyReplicas != *deployment.Spec.Replicas {
				return false, nil
			}

			if deployment.Status.AvailableReplicas != *deployment.Spec.Replicas {
				return false, nil
			}

			return true, nil
		},
	)
}

func isPodReady(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}

	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
			return true
		}
	}

	return false
}

func (c *Client) GetPodStatus(opts *WaitOptions, selector string) ([]PodStatus, error) {
	pods, err := c.clientset.CoreV1().Pods(opts.Namespace).List(context.Background(), metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list pods: %w", err)
	}

	var statuses []PodStatus
	for _, pod := range pods.Items {
		statuses = append(statuses, PodStatus{
			Name:      pod.Name,
			Phase:     string(pod.Status.Phase),
			Ready:     isPodReady(&pod),
			Restarts:  getPodRestartCount(&pod),
			Age:       time.Since(pod.CreationTimestamp.Time).Round(time.Second),
			IP:        pod.Status.PodIP,
			Node:      pod.Spec.NodeName,
		})
	}

	return statuses, nil
}

type PodStatus struct {
	Name     string
	Phase    string
	Ready    bool
	Restarts int32
	Age      time.Duration
	IP       string
	Node     string
}

func getPodRestartCount(pod *corev1.Pod) int32 {
	var restarts int32
	for _, status := range pod.Status.ContainerStatuses {
		restarts += status.RestartCount
	}
	return restarts
}
