package runners

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/yzxingtu2026/ainp/platform/framework/authentication"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Authenticate is scoped to runner routes. Runner tokens never enter the web Action chain.
func (s *Service) Authenticate(limiter authentication.RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		peer, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
		if !limiter.Allow(ctx, peer) {
			response.Fail(c, errs.New(errs.CodeTooManyRequests, "too many requests"))
			c.Abort()
			return
		}
		scheme, secret, _ := strings.Cut(c.GetHeader("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			secret = ""
		}
		ctx, err := s.authenticate(ctx, secret)
		if err != nil {
			response.Fail(c, err)
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func nodeHandler[T any](fn func(context.Context, T) (protocol.Acknowledgement, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
		dec.DisallowUnknownFields()
		var req T
		if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
			response.Fail(c, errs.New(errs.CodeValidation, "invalid request"))
			return
		}
		if err := validation.Struct(req); err != nil {
			response.Fail(c, err)
			return
		}
		data, err := fn(c.Request.Context(), req)
		if err != nil {
			response.Fail(c, err)
			return
		}
		response.OK(c, data)
	}
}
func (s *Service) RegisterHTTP(engine *gin.Engine) {
	auth := s.Authenticate(authentication.NewMemoryRateLimiter(600, time.Minute))
	engine.POST(protocol.DeclarePath, auth, nodeHandler(s.Declare))
	engine.POST(protocol.HeartbeatPath, auth, nodeHandler(s.Heartbeat))
}
