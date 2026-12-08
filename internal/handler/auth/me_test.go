package authhandler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

type stubVerifier struct{}

func (stubVerifier) Verify(token string) (int64, error) {
	if token == "good" {
		return 5, nil
	}
	return 0, errors.New("bad token")
}

func TestMe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/me", RequireAuth(stubVerifier{}), Me)

	for _, tc := range []struct {
		header   string
		wantCode int
		wantBody string
	}{
		{"Bearer good", http.StatusOK, `{"user_id":5}`},
		{"Bearer bad", http.StatusUnauthorized, `{"error":"invalid token"}`},
		{"", http.StatusUnauthorized, `{"error":"missing bearer token"}`},
	} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, tc.wantCode, w.Code, tc.header)
		assert.JSONEq(t, tc.wantBody, w.Body.String(), tc.header)
	}
}
