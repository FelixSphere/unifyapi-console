package service

// UNIFYAPI-FORK: a period with no usage must still encode as a list. The
// profit screen reads lines.length, and null there took the whole page down.

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestEmptyPeriodEncodesLinesAsAList(t *testing.T) {
	for _, groupBy := range []GroupBy{GroupByModel, GroupByVendor, GroupByCustomer, GroupByChannel, GroupByDay} {
		encoded, err := common.Marshal(Reconcile(nil, groupBy))
		require.NoError(t, err)
		require.Contains(t, string(encoded), `"lines":[]`, "group_by=%s", groupBy)
	}
}
