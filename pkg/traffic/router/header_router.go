package router

import (
	"net/http"
)

type HeaderRule struct {
	HeaderName  string
	HeaderValue string
	TargetAddr  string
}

type HeaderRouter struct {
	BaseRouter
	rules []HeaderRule
}

func NewHeaderRouter(targets []RouteTarget, rules []HeaderRule) *HeaderRouter {
	hr := &HeaderRouter{
		rules: make([]HeaderRule, len(rules)),
	}
	copy(hr.rules, rules)
	for _, t := range targets {
		hr.AddTarget(t)
	}
	return hr
}

func (hr *HeaderRouter) Route(req *http.Request) (*RouteTarget, error) {
	hr.mu.RLock()
	defer hr.mu.RUnlock()

	for _, rule := range hr.rules {
		val := req.Header.Get(rule.HeaderName)
		if val == rule.HeaderValue {
			for _, t := range hr.targets {
				if t.Addr == rule.TargetAddr {
					return &t, nil
				}
			}
		}
	}

	if len(hr.targets) > 0 {
		return &hr.targets[0], nil
	}

	return nil, ErrNoRoute
}

func (hr *HeaderRouter) AddRule(rule HeaderRule) {
	hr.mu.Lock()
	defer hr.mu.Unlock()
	hr.rules = append(hr.rules, rule)
}

func (hr *HeaderRouter) RemoveRule(headerName, headerValue string) {
	hr.mu.Lock()
	defer hr.mu.Unlock()
	for i, r := range hr.rules {
		if r.HeaderName == headerName && r.HeaderValue == headerValue {
			hr.rules = append(hr.rules[:i], hr.rules[i+1:]...)
			return
		}
	}
}

func (hr *HeaderRouter) GetRules() []HeaderRule {
	hr.mu.RLock()
	defer hr.mu.RUnlock()
	result := make([]HeaderRule, len(hr.rules))
	copy(result, hr.rules)
	return result
}
