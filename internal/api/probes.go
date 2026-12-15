package api

import (
	"errors"
	"net/http"

	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/astergaze-solutions/heynats/internal/probe"
	"github.com/gin-gonic/gin"
)

// runProbe handles POST /probes: measures latency from the HeyNATS host.
// Closing the request cancels the run.
func runProbe(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	var req probe.Request
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind must be request, publish or jetstream"})
		return
	}
	if err := req.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Subject != "" && !literalSubject(req.Subject) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "subject must be a literal subject, without wildcards"})
		return
	}
	r, err := conn.Probe(c.Request.Context(), req)
	switch {
	case errors.Is(err, pkg.ErrProbeRunning):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to start the probe", "details": err.Error()})
	default:
		c.JSON(http.StatusOK, r)
	}
}
