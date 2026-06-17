package xdsclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

type ConfigType string

const (
	ConfigTypeLDS ConfigType = "lds"
	ConfigTypeRDS ConfigType = "rds"
	ConfigTypeCDS ConfigType = "cds"
	ConfigTypeEDS ConfigType = "eds"
	ConfigTypeAll ConfigType = "all"
)

type Client struct {
	clientset  *kubernetes.Clientset
	restConfig *rest.Config
	namespace  string
}

func NewClient(clientset *kubernetes.Clientset, restConfig *rest.Config, namespace string) *Client {
	return &Client{
		clientset:  clientset,
		restConfig: restConfig,
		namespace:  namespace,
	}
}

func (c *Client) GetConfigDump(ctx context.Context, podName string, configType ConfigType, adminPort int) (*ConfigDump, error) {
	stopCh := make(chan struct{}, 1)
	defer close(stopCh)

	localPort, err := c.portForward(ctx, podName, adminPort, stopCh)
	if err != nil {
		return nil, fmt.Errorf("failed to port forward: %w", err)
	}

	url := fmt.Sprintf("http://localhost:%d/config_dump", localPort)
	if configType != ConfigTypeAll {
		url = fmt.Sprintf("%s?resource=%s", url, configType)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to get config dump: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, string(body))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return &ConfigDump{
		PodName:    podName,
		ConfigType: configType,
		Data:       data,
	}, nil
}

func (c *Client) portForward(ctx context.Context, podName string, remotePort int, stopCh <-chan struct{}) (int, error) {
	req := c.clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(c.namespace).
		Name(podName).
		SubResource("portforward")

	transport, upgrader, err := spdy.RoundTripperFor(c.restConfig)
	if err != nil {
		return 0, fmt.Errorf("failed to create round tripper: %w", err)
	}

	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, req.URL())

	ports := []string{fmt.Sprintf("0:%d", remotePort)}
	readyCh := make(chan struct{})
	errorCh := make(chan error, 1)

	fw, err := portforward.New(dialer, ports, stopCh, readyCh, io.Discard, io.Discard)
	if err != nil {
		return 0, fmt.Errorf("failed to create port forwarder: %w", err)
	}

	go func() {
		if err := fw.ForwardPorts(); err != nil {
			errorCh <- err
		}
	}()

	select {
	case <-readyCh:
		ports, err := fw.GetPorts()
		if err != nil {
			return 0, fmt.Errorf("failed to get forwarded ports: %w", err)
		}
		if len(ports) == 0 {
			return 0, fmt.Errorf("no ports forwarded")
		}
		return int(ports[0].Local), nil
	case err := <-errorCh:
		return 0, err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

type ConfigDump struct {
	PodName    string
	ConfigType ConfigType
	Data       []byte
}

func ParseConfigType(s string) (ConfigType, error) {
	switch strings.ToLower(s) {
	case string(ConfigTypeLDS):
		return ConfigTypeLDS, nil
	case string(ConfigTypeRDS):
		return ConfigTypeRDS, nil
	case string(ConfigTypeCDS):
		return ConfigTypeCDS, nil
	case string(ConfigTypeEDS):
		return ConfigTypeEDS, nil
	case string(ConfigTypeAll):
		return ConfigTypeAll, nil
	default:
		return "", fmt.Errorf("invalid config type: %s (must be lds, rds, cds, eds, or all)", s)
	}
}
