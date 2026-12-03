// Package mettrecho is mettr's middleware for Echo (v5):
//
//	e.Use(mettrecho.Middleware(client))
package mettrecho

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"
	mettr "github.com/mettrhq/mettr-go"
)

// Middleware serves the first-party proxy, and sends a crawler's visit as a
// crawl, a 404 as an error, an error or panic by its type (a client's error,
// under 500, is not one) and a sample of response times by route.
func Middleware(client *mettr.Client) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if client.ServeProxy(c.Response(), c.Request()) {
				return nil
			}

			r, end := client.Begin(c.Request())
			c.SetRequest(r)

			defer func() {
				if failure := recover(); failure != nil {
					end(http.StatusInternalServerError, failure)
					panic(failure)
				}
			}()

			err := next(c)
			mettr.SetRoute(r.Context(), c.Path())
			end(status(c, err))

			return err
		}
	}
}

// status is the response's, or, when the handler returned an error (Echo
// writes it later), the error's; an error without one is a 500 to report.
func status(c *echo.Context, err error) (int, any) {
	if err == nil {
		response, unwrapped := echo.UnwrapResponse(c.Response())
		if unwrapped != nil || response.Status == 0 {
			return http.StatusOK, nil
		}
		return response.Status, nil
	}

	var coder echo.HTTPStatusCoder
	if errors.As(err, &coder) {
		return coder.StatusCode(), err
	}
	return http.StatusInternalServerError, err
}
