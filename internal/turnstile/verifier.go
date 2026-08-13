// Package turnstile validates Cloudflare Turnstile tokens for administrator login.
package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

const siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

type Verifier struct {
	Endpoint string
	Client   *http.Client
}

func New() *Verifier { return &Verifier{Endpoint: siteverifyURL} }

func (v *Verifier) Verify(ctx context.Context, token, secret, remoteIP, hostname, proxyURL string) (bool, error) {
	if token == "" || len(token) > 2048 || secret == "" || hostname == "" {
		return false, nil
	}
	policy := outbound.Policy{}
	if proxyURL != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return false, errors.New("turnstile proxy is invalid")
		}
		policy.ProxyURL = parsed
	}
	client := v.Client
	if client == nil {
		client = outbound.NewClient(policy, false, nil, 5*time.Second)
	}
	if v.Client == nil {
		if transport, ok := client.Transport.(*http.Transport); ok {
			defer transport.CloseIdleConnections()
		}
	}
	form := url.Values{"secret": {secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, v.Endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("create turnstile request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		return false, errors.New("turnstile verification unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false, errors.New("turnstile verification unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(body) > 64<<10 {
		return false, errors.New("turnstile verification response invalid")
	}
	var result struct {
		Success  bool   `json:"success"`
		Hostname string `json:"hostname"`
		Action   string `json:"action"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	if decoder.Decode(&result) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false, errors.New("turnstile verification response invalid")
	}
	return result.Success && result.Action == "login" && strings.EqualFold(strings.TrimSuffix(result.Hostname, "."), strings.TrimSuffix(hostname, ".")), nil
}
