package mlai

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

type requestOptions struct {
	action        string
	token         string
	authenticated bool
	method        string
	payload       any
}

func (c *Client) do(ctx context.Context, path string, opts requestOptions) (gjson.Result, error) {
	if c == nil || c.http == nil {
		return gjson.Result{}, errors.New("mlai: client is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	method := opts.method
	if method == "" {
		method = http.MethodPost
	}
	var body io.Reader
	if opts.payload != nil {
		encoded, err := json.Marshal(opts.payload)
		if err != nil {
			return gjson.Result{}, fmt.Errorf("mlai: encode request: %w", err)
		}
		body = bytes.NewReader(encoded)
	} else if method != http.MethodGet {
		body = bytes.NewReader([]byte("{}"))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL()+path, body)
	if err != nil {
		return gjson.Result{}, fmt.Errorf("mlai: build request: %w", err)
	}
	applyClientHeaders(req.Header)
	if opts.authenticated {
		token := strings.TrimSpace(opts.token)
		if token == "" {
			return gjson.Result{}, &Error{Status: http.StatusUnauthorized, Code: CodeSignInRequired, Message: "sign in to ML AI Code first"}
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return gjson.Result{}, fmt.Errorf("mlai: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	decoded, err := decodeClientBody(resp)
	if err != nil {
		return gjson.Result{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(decoded, maxBodyBytes))
	if err != nil {
		return gjson.Result{}, fmt.Errorf("mlai: read response: %w", err)
	}
	parsed := gjson.ParseBytes(raw)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return gjson.Result{}, parseAPIError(resp.StatusCode, parsed, raw)
	}
	if opts.action != "" {
		if state := parsed.Get("state").String(); state == "failed" || state == "error" {
			return gjson.Result{}, parseAPIError(resp.StatusCode, parsed, raw)
		}
	}
	return parsed, nil
}

func decodeClientBody(resp *http.Response) (io.Reader, error) {
	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	if encoding == "" || encoding == "identity" {
		return resp.Body, nil
	}
	switch encoding {
	case "gzip", "x-gzip":
		reader, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("mlai: decode gzip response: %w", err)
		}
		return reader, nil
	case "deflate":
		if reader, err := zlib.NewReader(resp.Body); err == nil {
			return reader, nil
		}
		return flate.NewReader(resp.Body), nil
	default:
		return nil, fmt.Errorf("mlai: unsupported response encoding %q", encoding)
	}
}

func applyClientHeaders(header http.Header) {
	header.Set("Accept", "application/json")
	header.Set("Accept-Encoding", DeviceEncoding)
	header.Set("Accept-Language", DeviceAcceptLang)
	header.Set("Content-Type", "application/json")
	header.Set("Sec-Fetch-Mode", DeviceFetchMode)
	header.Set("User-Agent", DeviceUserAgent)
	header.Set("X-MLAI-Client", ClientSurface)
	header.Set("X-MLAI-Version", ClientVersion)
	header.Set("X-MLAI-Protocol", ProtocolVersion)
}

func parseAPIError(status int, parsed gjson.Result, raw []byte) *Error {
	code := firstNonEmpty(
		strings.TrimSpace(parsed.Get("code").String()),
		strings.TrimSpace(parsed.Get("error.code").String()),
	)
	message := firstNonEmpty(
		strings.TrimSpace(parsed.Get("message").String()),
		strings.TrimSpace(parsed.Get("error.message").String()),
		strings.TrimSpace(parsed.Get("error").String()),
		strings.TrimSpace(parsed.Get("detail").String()),
	)
	if message == "" && code == "" {
		truncated := strings.TrimSpace(string(raw))
		if len(truncated) > 400 {
			truncated = truncated[:400]
		}
		message = truncated
	}
	apiErr := &Error{
		Status:   status,
		Code:     code,
		Message:  message,
		Step:     strings.TrimSpace(parsed.Get("step").String()),
		RetryKey: strings.TrimSpace(parsed.Get("retryKey").String()),
	}
	if apiErr.Code == "" && status == http.StatusUnauthorized {
		apiErr.Code = CodeSignInRequired
	}
	return apiErr
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
