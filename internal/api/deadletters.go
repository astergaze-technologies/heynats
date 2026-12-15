package api

import (
	"net/http"
	"strings"

	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/gin-gonic/gin"
)

type deadLetterOp struct {
	Items   []pkg.MsgRef `json:"items" binding:"required,min=1,dive"`
	Subject string       `json:"subject"` // republish only; empty = original subject
}

func listDeadLetters(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	l, err := conn.DeadLetters(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to read dead letters", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": l.Items, "captured": l.Captured, "capture": pkg.CaptureConfig})
}

func bindDeadLetterOp(c *gin.Context) (*deadLetterOp, bool) {
	var op deadLetterOp
	if err := c.ShouldBindJSON(&op); err != nil || len(op.Items) > pkg.MaxDeadLetterOp {
		c.JSON(http.StatusBadRequest, gin.H{"error": "items must hold 1-100 {stream, seq}"})
		return nil, false
	}
	if op.Subject != "" && !literalSubject(op.Subject) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "subject must be a literal subject, without wildcards"})
		return nil, false
	}
	return &op, true
}

func republishDeadLetters(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if op, ok := bindDeadLetterOp(c); ok {
		failed := conn.Republish(c.Request.Context(), op.Items, op.Subject)
		c.JSON(http.StatusOK, gin.H{"done": len(op.Items) - len(failed), "failed": failed})
	}
}

func deleteDeadLetters(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if op, ok := bindDeadLetterOp(c); ok {
		failed := conn.DeleteMsgs(c.Request.Context(), op.Items)
		c.JSON(http.StatusOK, gin.H{"done": len(op.Items) - len(failed), "failed": failed})
	}
}

func captureDeadLetters(c *gin.Context) {
	conn, _ := GetNatsCredentialFromContext(c)
	if err := conn.CaptureDeadLetters(c.Request.Context()); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create the capture stream", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"captured": true})
}

// literalSubject: a subject one can publish to, without wildcards or empty tokens.
func literalSubject(s string) bool {
	return s != "" && !strings.ContainsAny(s, "*> \t\r\n") && !strings.Contains(s, "..") &&
		!strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".")
}
