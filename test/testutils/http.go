package testutils

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"
)

type HTTPRequestBuilder struct {
	method  string
	url     string
	headers http.Header
	body    io.Reader
	timeout time.Duration
}

func NewHTTPRequest(method, url string) *HTTPRequestBuilder {
	return &HTTPRequestBuilder{
		method:  method,
		url:     url,
		headers: make(http.Header),
		timeout: 30 * time.Second,
	}
}

func (b *HTTPRequestBuilder) WithHeader(key, value string) *HTTPRequestBuilder {
	b.headers.Set(key, value)
	return b
}

func (b *HTTPRequestBuilder) WithHeaders(headers map[string]string) *HTTPRequestBuilder {
	for k, v := range headers {
		b.headers.Set(k, v)
	}
	return b
}

func (b *HTTPRequestBuilder) WithJSONBody(v interface{}) *HTTPRequestBuilder {
	data, _ := json.Marshal(v)
	b.body = bytes.NewBuffer(data)
	b.headers.Set("Content-Type", "application/json")
	return b
}

func (b *HTTPRequestBuilder) WithBody(body string) *HTTPRequestBuilder {
	b.body = strings.NewReader(body)
	return b
}

func (b *HTTPRequestBuilder) WithTimeout(timeout time.Duration) *HTTPRequestBuilder {
	b.timeout = timeout
	return b
}

func (b *HTTPRequestBuilder) Do() (*http.Response, error) {
	req, err := http.NewRequest(b.method, b.url, b.body)
	if err != nil {
		return nil, err
	}
	req.Header = b.headers

	client := &http.Client{
		Timeout: b.timeout,
	}
	return client.Do(req)
}

func (b *HTTPRequestBuilder) DoJSON(v interface{}) (*http.Response, error) {
	resp, err := b.Do()
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if v != nil {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return resp, err
		}
		if err := json.Unmarshal(body, v); err != nil {
			return resp, err
		}
	}
	return resp, nil
}

type ResponseRecorder struct {
	*httptest.ResponseRecorder
}

func NewResponseRecorder() *ResponseRecorder {
	return &ResponseRecorder{
		ResponseRecorder: httptest.NewRecorder(),
	}
}

func (r *ResponseRecorder) BodyString() string {
	return r.Body.String()
}

func (r *ResponseRecorder) DecodeJSON(v interface{}) error {
	return json.Unmarshal(r.Body.Bytes(), v)
}

func MustNewRequest(method, target string, body io.Reader) *http.Request {
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		panic(err)
	}
	return req
}

func ParseURL(u string) *url.URL {
	parsed, err := url.Parse(u)
	if err != nil {
		panic(err)
	}
	return parsed
}

type RoundTripperFunc func(req *http.Request) (*http.Response, error)

func (f RoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func MockHTTPClient(fn RoundTripperFunc) *http.Client {
	return &http.Client{
		Transport: fn,
	}
}

func NewMockResponse(statusCode int, body string, headers map[string]string) *http.Response {
	resp := &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
	for k, v := range headers {
		resp.Header.Set(k, v)
	}
	return resp
}

func NewMockJSONResponse(statusCode int, v interface{}) *http.Response {
	data, _ := json.Marshal(v)
	return NewMockResponse(statusCode, string(data), map[string]string{
		"Content-Type": "application/json",
	})
}

func SendRequest(t TestingT, method, url string, body interface{}, headers map[string]string) (*http.Response, []byte) {
	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("failed to marshal body: %v", err)
		}
		reqBody = bytes.NewBuffer(data)
	}

	req, err := http.NewRequest(method, url, reqBody)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read response: %v", err)
	}

	return resp, respBody
}

func AssertStatusCode(t TestingT, resp *http.Response, expected int) {
	if resp.StatusCode != expected {
		t.Errorf("expected status %d, got %d", expected, resp.StatusCode)
	}
}

func AssertHeader(t TestingT, resp *http.Response, key, expected string) {
	actual := resp.Header.Get(key)
	if actual != expected {
		t.Errorf("expected header %s: expected %q, got %q", key, expected, actual)
	}
}
