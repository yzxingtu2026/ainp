package httpserver

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
)

func registerRunActions(r *gin.Engine, actions *action.Registry) {
	run := r.Group(auth.RunPrefix, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ac := auth.MustFromContext(c.Request.Context())
		if !ac.Authenticated || ac.Principal.Kind != auth.PrincipalKindRun || ac.ClientSurface != auth.RunSurface || ac.Audience != auth.RunAudience {
			response.Fail(c, errs.New(errs.CodeUnauthorized, "run credential required"))
			c.Abort()
		}
	})
	run.POST("actions/:id", func(c *gin.Context) {
		id := c.Param("id")
		// Do not distinguish unknown IDs or compatibility aliases from
		// inaccessible Actions. Registered targets still go through Invoke.
		if _, ok := actions.Get(id); !ok {
			response.Fail(c, errs.New(errs.CodeForbidden, "action unavailable"))
			return
		}
		actionHTTPHandler(actions, id)(c)
	})
	run.GET("actions", func(c *gin.Context) {
		var page pagination.Request
		for key, field := range map[string]*int{"page": &page.Page, "page_size": &page.PageSize} {
			if raw, ok := c.GetQuery(key); ok {
				value, err := strconv.Atoi(raw)
				if err != nil {
					response.Fail(c, errs.Validation("invalid pagination", errs.FieldError{Field: key, MessageKey: "validation.invalid"}))
					return
				}
				*field = value
			}
		}
		page.Normalize()
		if err := validation.Struct(page); err != nil {
			response.Fail(c, err)
			return
		}
		items := action.ProjectRunActions(actions, auth.MustFromContext(c.Request.Context()))
		// Bound the page before computing the offset to avoid integer overflow.
		start := len(items)
		if page.Page-1 <= len(items)/page.PageSize {
			start = page.Offset()
		}
		response.OK(c, pagination.NewResult(items[start:min(start+page.PageSize, len(items))], int64(len(items)), page))
	})
}
