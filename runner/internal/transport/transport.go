// Package transport restricts node traffic to TLS (or loopback fixtures).
package transport

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func URL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err == nil && u.User == nil && u.Hostname() != "" && u.Fragment == "" {
		if u.Scheme == "https" || u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback() {
			return u, nil
		}
	}
	return nil, errors.New("请配置 HTTPS 地址，本机测试可使用回环 IP")
}

func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func Base(raw string) (string, error) {
	u, err := URL(raw)
	if err != nil || u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("平台 API 基地址无效")
	}
	return strings.TrimRight(u.String(), "/"), nil
}
