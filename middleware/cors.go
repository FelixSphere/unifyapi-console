package middleware

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func CORS() gin.HandlerFunc {
	config := cors.DefaultConfig()
	config.AllowAllOrigins = true
	config.AllowCredentials = true
	config.AllowMethods = []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"}
	config.AllowHeaders = []string{"*"}
	// Let a frontend served from FRONTEND_BASE_URL read the build id too.
	config.ExposeHeaders = []string{common.BuildIDHeader}
	return cors.New(config)
}

func Version() gin.HandlerFunc {
	return func(c *gin.Context) {
		// UNIFYAPI-FORK: upstream's X-New-Api-Version header is gone. It
		// named the software and both version strings on every response,
		// relay included, and nothing read it (the SPA compares build ids,
		// and the ops scripts read /api/status). Operator decision
		// 2026-12-05, part of hiding who is behind the gateway.
		//
		// The build id does change per release. The SPA compares it against
		// its own to detect a stale bundle (web/src/lib/stale-bundle.ts);
		// the header names only this product, not the stack.
		if common.BuildID != "" {
			c.Header(common.BuildIDHeader, common.BuildID)
		}
		c.Next()
	}
}
