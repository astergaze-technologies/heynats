package api

import (
	"net/http"

	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/gin-gonic/gin"
)

// diagnoseDelivery handles POST /diagnose/delivery: "why didn't my message arrive?"
func diagnoseDelivery(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	var req pkg.DeliveryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "target must be subscriber, stream, consumer or kv"})
		return
	}
	if err := req.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	subj := req.Subject
	if req.Target == "kv" {
		subj = "$KV." + req.Bucket + "." + req.Key
	}
	if !literalSubject(subj) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "subject must be a literal subject, without wildcards"})
		return
	}
	r, err := conn.DiagnoseDelivery(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to run the checks", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, r)
}
