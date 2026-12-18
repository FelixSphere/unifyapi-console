/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package logger

import (
	"regexp"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
)

// UNIFYAPI-FORK: FormatQuota is quoted in the balance refusals an API caller
// reads ("...remaining balance is $0.000002..."). It used the full-width
// dollar sign U+FF04 and LogQuota appended "额度", so English text came out
// with a symbol that looks wrong and a Chinese word in it.

func TestQuotaAmountsUseTheASCIIDollarSignAndNoChinese(t *testing.T) {
	setting := operation_setting.GetGeneralSetting()
	previous := setting.QuotaDisplayType
	t.Cleanup(func() { setting.QuotaDisplayType = previous })
	setting.QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	quota := int(common.QuotaPerUnit / 2)
	assert.Equal(t, "$0.500000", FormatQuota(quota))
	assert.Equal(t, "$0.500000", LogQuota(quota))

	han := regexp.MustCompile(`\p{Han}`)
	for _, displayType := range []string{operation_setting.QuotaDisplayTypeUSD, operation_setting.QuotaDisplayTypeCNY,
		operation_setting.QuotaDisplayTypeCustom, operation_setting.QuotaDisplayTypeTokens} {
		setting.QuotaDisplayType = displayType
		for _, s := range []string{FormatQuota(quota), LogQuota(quota)} {
			assert.NotContains(t, s, "＄", displayType)
			assert.False(t, han.MatchString(s), "%s: %q", displayType, s)
		}
	}
}
