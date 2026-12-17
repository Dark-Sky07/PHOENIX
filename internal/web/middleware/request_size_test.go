package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequestBodyLimitMiddlewareRejectsOversizedContentLength(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestBodyLimitMiddleware())
	router.POST("/api", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	req := httptest.NewRequest(http.MethodPost, "/api", bytes.NewReader(nil))
	req.ContentLength = MaxRequestBodyBytes + 1
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestRequestBodyLimitMiddlewareCapsChunkedRequestAndExemptsDatabaseImport(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestBodyLimitMiddleware())
	router.POST("/api", func(c *gin.Context) {
		_, err := io.Copy(io.Discard, c.Request.Body)
		var maxErr *http.MaxBytesError
		if err == nil || !errors.As(err, &maxErr) {
			t.Fatalf("body read error = %v, want MaxBytesError", err)
		}
		c.Status(http.StatusNoContent)
	})
	router.POST("/panel/api/server/importDB", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	large := bytes.Repeat([]byte("x"), int(MaxRequestBodyBytes)+1)
	chunked := httptest.NewRequest(http.MethodPost, "/api", bytes.NewReader(large))
	chunked.ContentLength = -1
	chunkedRec := httptest.NewRecorder()
	router.ServeHTTP(chunkedRec, chunked)
	if chunkedRec.Code != http.StatusNoContent {
		t.Fatalf("chunked status = %d", chunkedRec.Code)
	}

	importReq := httptest.NewRequest(http.MethodPost, "/panel/api/server/importDB", bytes.NewReader(nil))
	importReq.ContentLength = MaxRequestBodyBytes + 1
	importRec := httptest.NewRecorder()
	router.ServeHTTP(importRec, importReq)
	if importRec.Code != http.StatusNoContent {
		t.Fatalf("database import route status = %d, want %d", importRec.Code, http.StatusNoContent)
	}
}
