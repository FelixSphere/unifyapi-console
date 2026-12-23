/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: vendor-scoped API keys. See service/unifyapi_token_vendor.go.

// tokenVendorOffers lists the vendors a login in userGroup may create a key
// for: the priced models its group can route, by vendor, with its discount.
// Unpriced models are left out for the same reason /v1/models leaves them out:
// a request for one is refused before it is routed.
func tokenVendorOffers(userGroup string) []service.VendorOffer {
	routable := model.GetGroupEnabledModels(userGroup)
	priced := make([]string, 0, len(routable))
	for _, name := range routable {
		if helper.HasModelBillingConfig(name) {
			priced = append(priced, name)
		}
	}
	return service.VendorOffersFor(userGroup, priced)
}

// GetSelfTokenVendors serves the key-creation vendor picker.
func GetSelfTokenVendors(c *gin.Context) {
	userGroup, err := getTokenRequestUserGroup(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"vendors":            tokenVendorOffers(userGroup),
			"all_models_allowed": service.MayCreateAllModelsKey(userGroup, c.GetInt("role")),
		},
	})
}

// tokenVendorIsAvailable: a customer may bind a key only to a vendor its group
// can route, which is what keeps Anthropic CVP to those with a Mythos or CVP
// channel. An admin may bind any known vendor.
func tokenVendorIsAvailable(c *gin.Context, userGroup, vendor string) bool {
	if _, known := service.LookupTokenVendor(vendor); !known {
		return false
	}
	if c.GetInt("role") >= common.RoleAdminUser {
		return true
	}
	for _, offer := range tokenVendorOffers(userGroup) {
		if offer.Id == vendor {
			return true
		}
	}
	return false
}

// resolveTokenVendor decides the vendors a create or an update leaves on a key.
// requested is one vendor id or several joined by commas; the key stores them
// as service.FormatTokenVendors spells them.
//
// Several vendors are for new keys only (operator, 2026-12-23): existing keys
// stay exactly as they are. On create every vendor must be one the login may
// bind. On update a request that names no vendor keeps the current ones, a
// single vendor behaves as it always has, and a list is accepted only when it
// is the list the key already holds; no edit can turn a key into a
// multi-vendor set it did not already have.
func resolveTokenVendor(c *gin.Context, userGroup string, creating bool, current string, requested *string) (string, bool) {
	if requested == nil && !creating {
		return current, true
	}
	var ids []string
	if requested != nil {
		ids = service.ParseTokenVendors(*requested)
	}
	vendor := service.FormatTokenVendors(ids)
	if vendor == "" {
		if !creating && current == "" {
			return "", true
		}
		if !service.MayCreateAllModelsKey(userGroup, c.GetInt("role")) {
			common.ApiErrorI18n(c, i18n.MsgTokenVendorRequired)
			return "", false
		}
		return "", true
	}
	if !creating && vendor == current {
		return current, true
	}
	if len(service.ParseTokenVendors(vendor)) > 1 {
		if !creating {
			common.ApiErrorI18n(c, i18n.MsgTokenVendorMultiOnUpdate)
			return "", false
		}
		if len(vendor) > service.TokenVendorListMaxLength {
			common.ApiErrorI18n(c, i18n.MsgTokenVendorListTooLong)
			return "", false
		}
	}
	for _, id := range service.ParseTokenVendors(vendor) {
		if !tokenVendorIsAvailable(c, userGroup, id) {
			common.ApiErrorI18n(c, i18n.MsgTokenVendorUnavailable, map[string]any{"Vendor": id})
			return "", false
		}
	}
	return vendor, true
}
