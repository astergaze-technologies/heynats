package api

import (
	"net/http"
	"strconv"

	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/gin-gonic/gin"
)

const maxEventsPage = 1000

// listEvents returns ?since=<id> events from the ring, at most ?limit= (1000).
func listEvents(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if conn.Events == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Event collection is turned off"})
		return
	}
	since, err1 := strconv.ParseUint(c.DefaultQuery("since", "0"), 10, 64)
	limit, err2 := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(maxEventsPage)))
	if err1 != nil || err2 != nil || limit < 1 || limit > maxEventsPage {
		c.JSON(http.StatusBadRequest, gin.H{"error": "since must be an event id and limit 1-1000"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"events": conn.Events.Since(since, limit),
		"source": conn.Monitor.Source(),
	})
}

// liveEvents streams each new event as SSE until the client goes away.
func liveEvents(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if conn.Events == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Event collection is turned off"})
		return
	}
	ch, stop := conn.Events.Watch()
	defer stop()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case e := <-ch:
			_, _ = c.Writer.WriteString("data: " + string(pkg.MustToJSON(e)) + "\n\n")
			c.Writer.Flush()
		}
	}
}
