package api

import (
	"errors"
	"net/http"

	"github.com/astergaze-solutions/heynats/internal/monitor"
	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/gin-gonic/gin"
)

// sampleSubjects streams a traffic sample's counts as SSE, about once a second,
// ending with the finished sample (stopped set). Closing the stream stops it.
func sampleSubjects(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	started := false
	write := func(s monitor.Sample) {
		if !started {
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			started = true
		}
		_, _ = c.Writer.WriteString("data: " + string(pkg.MustToJSON(s)) + "\n\n")
		c.Writer.Flush()
	}
	s, err := conn.Monitor.Sample(c.Request.Context(), c.Query("prefix"), write)
	switch {
	case errors.Is(err, monitor.ErrBadRequest):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case err != nil && !started:
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to sample traffic", "details": err.Error()})
	default:
		write(s)
	}
}
