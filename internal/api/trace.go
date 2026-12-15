package api

import (
	"net/http"

	"github.com/astergaze-solutions/heynats/internal/monitor"
	"github.com/gin-gonic/gin"
)

// traceMessage handles POST /trace: publishes a traced message (trace only
// unless deliver is set) and returns each server's report (NATS 2.11+).
func traceMessage(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if f := conn.Monitor.Feature("trace"); !f.OK {
		c.JSON(http.StatusForbidden, gin.H{"error": f.Reason})
		return
	}
	var req monitor.TraceRequest
	if err := c.ShouldBindJSON(&req); err != nil || !literalSubject(req.Subject) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "subject must be a literal subject, without wildcards"})
		return
	}
	tr, err := conn.Monitor.Trace(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to trace message", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, tr)
}
