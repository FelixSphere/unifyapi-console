/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package operation_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInternalUserIdsOption(t *testing.T) {
	t.Cleanup(func() { require.NoError(t, UpdateInternalUserIds("")) })

	require.NoError(t, UpdateInternalUserIds(""))
	assert.False(t, IsInternalUser(0))
	assert.False(t, IsInternalUser(1), "an empty list makes every account a customer")

	require.NoError(t, UpdateInternalUserIds(" 7, 42 ,7"))
	assert.True(t, IsInternalUser(7))
	assert.True(t, IsInternalUser(42))
	assert.False(t, IsInternalUser(4))

	for _, bad := range []string{"abc", "7,", "7,,42", "0", "-3", "7;42", "1.5"} {
		assert.Error(t, UpdateInternalUserIds(bad), "%q", bad)
	}
	assert.True(t, IsInternalUser(42), "a refused value leaves the loaded list alone")
}
