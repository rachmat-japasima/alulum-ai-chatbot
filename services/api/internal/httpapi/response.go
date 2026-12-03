package httpapi

import "github.com/gin-gonic/gin"

type meta struct {
	RequestID  string      `json:"request_id"`
	TraceID    string      `json:"trace_id"`
	Pagination *pagination `json:"pagination,omitempty"`
}

type pagination struct {
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
	Total  int64 `json:"total"`
}

type dataEnvelope struct {
	Data any  `json:"data"`
	Meta meta `json:"meta"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details,omitempty"`
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

func writeData(c *gin.Context, status int, data any, page *pagination) {
	response := meta{RequestID: c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey)}
	response.Pagination = page
	c.JSON(status, dataEnvelope{Data: data, Meta: response})
}

func writeError(c *gin.Context, status int, code, message string, details any) {
	c.JSON(status, errorEnvelope{Error: errorBody{
		Code:      code,
		Message:   message,
		RequestID: c.GetString(requestIDKey),
		Details:   details,
	}})
}
