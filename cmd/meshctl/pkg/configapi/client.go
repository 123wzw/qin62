package configapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Client struct {
	baseURL    string
	httpClient *http.Client
	apiKey     string
}

type ClientOption func(*Client)

func WithAPIKey(apiKey string) ClientOption {
	return func(c *Client) {
		c.apiKey = apiKey
	}
}

func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *Client) {
		c.httpClient.Timeout = timeout
	}
}

func NewClient(baseURL string, opts ...ClientOption) *Client {
	client := &Client{
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}

	for _, opt := range opts {
		opt(client)
	}

	return client
}

func (c *Client) doRequest(ctx context.Context, method, path string, body interface{}, result interface{}) error {
	var reqBody io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonBody)
	}

	url := fmt.Sprintf("%s%s", c.baseURL, path)
	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		var errResp ErrorResponse
		if err := json.Unmarshal(respBody, &errResp); err == nil && errResp.Message != "" {
			return fmt.Errorf("API error: %s (code: %d)", errResp.Message, resp.StatusCode)
		}
		return fmt.Errorf("API request failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	if result != nil {
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("failed to read response: %w", err)
		}
		if err := json.Unmarshal(respBody, result); err != nil {
			return fmt.Errorf("failed to parse response: %w", err)
		}
	}

	return nil
}

type ErrorResponse struct {
	Message string `json:"message"`
	Code    string `json:"code"`
}

func (c *Client) GetTrafficPolicy(ctx context.Context, serviceName, namespace string) (*TrafficPolicy, error) {
	path := fmt.Sprintf("/api/v1/namespaces/%s/services/%s/traffic-policy", namespace, serviceName)
	var policy TrafficPolicy
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (c *Client) UpdateTrafficPolicy(ctx context.Context, serviceName, namespace string, policy *TrafficPolicy) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/services/%s/traffic-policy", namespace, serviceName)
	return c.doRequest(ctx, http.MethodPut, path, policy, nil)
}

func (c *Client) ListTrafficPolicies(ctx context.Context, namespace string) ([]TrafficPolicy, error) {
	path := fmt.Sprintf("/api/v1/namespaces/%s/traffic-policies", namespace)
	var policies []TrafficPolicy
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &policies); err != nil {
		return nil, err
	}
	return policies, nil
}

func (c *Client) GetStatus(ctx context.Context) (*StatusResponse, error) {
	path := "/api/v1/status"
	var status StatusResponse
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

func (c *Client) GetMeshStatus(ctx context.Context, namespace string) (*MeshStatus, error) {
	path := fmt.Sprintf("/api/v1/namespaces/%s/mesh-status", namespace)
	var status MeshStatus
	if err := c.doRequest(ctx, http.MethodGet, path, nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

type StatusResponse struct {
	Version   string    `json:"version"`
	Uptime    string    `json:"uptime"`
	Status    string    `json:"status"`
	Timestamp time.Time `json:"timestamp"`
	Components []ComponentStatus `json:"components"`
}

type ComponentStatus struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Version   string `json:"version"`
	Replicas  int32  `json:"replicas"`
	Ready     int32  `json:"ready"`
}

type MeshStatus struct {
	Namespace          string            `json:"namespace"`
	ControlPlaneStatus string            `json:"control_plane_status"`
	DataPlaneCount     int               `json:"dataplane_count"`
	ServicesCount      int               `json:"services_count"`
	TrafficPolicies    int               `json:"traffic_policies"`
	Components         []ComponentStatus `json:"components"`
}

type TrafficPolicy struct {
	ServiceName string          `json:"service_name"`
	Namespace   string          `json:"namespace"`
	Rules       []TrafficRule   `json:"rules"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type TrafficRule struct {
	Name        string              `json:"name"`
	Match       *TrafficMatch       `json:"match,omitempty"`
	Destinations []TrafficDestination `json:"destinations"`
	RetryPolicy *RetryPolicy        `json:"retry_policy,omitempty"`
	Timeout     string              `json:"timeout,omitempty"`
}

type TrafficMatch struct {
	Headers    map[string]string `json:"headers,omitempty"`
	Prefix     string            `json:"prefix,omitempty"`
	Method     string            `json:"method,omitempty"`
	QueryParams map[string]string `json:"query_params,omitempty"`
}

type TrafficDestination struct {
	Version string `json:"version"`
	Weight  int    `json:"weight"`
	Host    string `json:"host,omitempty"`
	Port    int32  `json:"port,omitempty"`
}

type RetryPolicy struct {
	Attempts      int      `json:"attempts"`
	PerTryTimeout string   `json:"per_try_timeout"`
	RetryOn       []string `json:"retry_on"`
}

type TrafficShiftRequest struct {
	ServiceName string              `json:"service_name"`
	Namespace   string              `json:"namespace"`
	FromVersion string              `json:"from_version"`
	ToVersion   string              `json:"to_version"`
	Weight      int                 `json:"weight"`
	Match       *TrafficMatch       `json:"match,omitempty"`
}

type TrafficShiftResponse struct {
	Success    bool         `json:"success"`
	Message    string       `json:"message"`
	Policy     TrafficPolicy `json:"policy"`
	PreviousWeights []VersionWeight `json:"previous_weights"`
	NewWeights  []VersionWeight `json:"new_weights"`
}

type VersionWeight struct {
	Version string `json:"version"`
	Weight  int    `json:"weight"`
}
