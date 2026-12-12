/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the contract SLA. RootAuth on the group, before any handler:
// it reads every customer's traffic and names failure classes per channel.
// See controller/unifyapi_sla_contract.go.
func registerSLAContractRoutes(apiRouter *gin.RouterGroup) {
	route := apiRouter.Group("/sla/contract")
	route.Use(middleware.RootAuth())
	{
		route.GET("", controller.GetSLAContract)
		route.GET("/report", controller.GetSLAContractReport)
		route.GET("/overview", controller.GetSLAContractOverview)
	}
}
