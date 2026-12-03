// Package mettrgin is mettr's middleware for Gin:
//
//	router.Use(gin.Recovery(), mettrgin.Middleware(client))
package mettrgin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	mettr "github.com/mettrhq/mettr-go"
)

// Middleware serves the first-party proxy, and sends a crawler's visit as a
// crawl, a 404 as an error, a panic by its type (then panics on, for
// gin.Recovery before it), the last error a 5xx response carries, and a
// sample of response times by route.
func Middleware(client *mettr.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		if client.ServeProxy(c.Writer, c.Request) {
			c.Abort()
			return
		}

		r, end := client.Begin(c.Request)
		c.Request = r

		defer func() {
			if failure := recover(); failure != nil {
				mettr.SetRoute(r.Context(), c.FullPath())
				end(http.StatusInternalServerError, failure)
				panic(failure)
			}
		}()

		c.Next()

		mettr.SetRoute(r.Context(), c.FullPath())
		status := c.Writer.Status()
		var failure any
		if last := c.Errors.Last(); last != nil && status >= http.StatusInternalServerError {
			failure = last.Err
		}
		end(status, failure)
	}
}
