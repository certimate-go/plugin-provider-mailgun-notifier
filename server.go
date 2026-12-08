package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	APIKey string `json:"apiKey"`
	Region string `json:"region"`
	Domain string `json:"domain"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}

	if strings.TrimSpace(access.APIKey) == "" {
		return nil, errors.New("apiKey is required")
	}
	if strings.TrimSpace(access.Domain) == "" {
		return nil, errors.New("domain is required")
	}
	if strings.TrimSpace(access.From) == "" {
		return nil, errors.New("from is required")
	}
	if strings.TrimSpace(access.To) == "" {
		return nil, errors.New("to is required")
	}

	if err := notify(ctx, access, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

var domainPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*[A-Za-z0-9]$`)

func notify(ctx context.Context, access accessConfig, subject, message string) error {
	host := "api.mailgun.net"
	switch access.Region {
	case "", "us":
	case "eu":
		host = "api.eu.mailgun.net"
	default:
		return errors.New("invalid Mailgun region")
	}
	if !domainPattern.MatchString(access.Domain) {
		return errors.New("invalid Mailgun sending domain")
	}
	form := url.Values{"from": {access.From}, "to": {access.To}, "subject": {subject}, "text": {message}}
	headers := http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("api:"+access.APIKey))}}
	endpoint := "https://" + host + "/v3/" + access.Domain + "/messages"
	_, err := send(ctx, http.MethodPost, endpoint, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), headers)
	return err
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func send(ctx context.Context, method, endpoint, contentType string, body io.Reader, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid notification URL")
	}
	for name, values := range headers {
		request.Header[name] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("request to provider failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, errors.New("failed to read provider response")
	}
	return data, nil
}
