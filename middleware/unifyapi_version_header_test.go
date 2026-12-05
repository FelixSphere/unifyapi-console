package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNoResponseNamesTheSoftwareVersion guards the removal of
// X-New-Api-Version: it said which software and which versions every
// response, relay included, came from. The build id header stays: it names
// only this product and the SPA needs it for stale-bundle detection.
func TestNoResponseNamesTheSoftwareVersion(t *testing.T) {
	originalBuildID := common.BuildID
	t.Cleanup(func() { common.BuildID = originalBuildID })
	common.BuildID = "build-under-test"

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(Version())
	engine.GET("/v1/chat/completions", func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	_, present := recorder.Header()[http.CanonicalHeaderKey("X-New-Api-Version")]
	assert.False(t, present, "no response may say what software or version this is")
	assert.Equal(t, "build-under-test", recorder.Header().Get(common.BuildIDHeader))
}
