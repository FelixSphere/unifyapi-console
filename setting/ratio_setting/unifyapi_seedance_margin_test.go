package ratio_setting

// UNIFYAPI-FORK: the Seedance 2.0 family is sold at the vendor's list price.
//
// The prices below are typed by hand from the vendor's page, never read back
// out of the catalog. A test that derived them from the table it is checking
// would pass no matter what the table said -- which is exactly how a tenfold
// gpt-4o error once went green here.
//
// It used to hold the family to a 20% margin over the supplier's rate. The
// operator dropped that rule on 2026-12-31.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedance20IsSoldAtTheVendorsListPrice(t *testing.T) {
	// USD per 1M tokens, BytePlus ModelArk list at 480p/720p without video
	// input, read 2026-12-28.
	listUSD := map[string]float64{
		"seedance-2.0":      7.00,
		"seedance2.0-pro":   7.00,
		"seedance-2.0-fast": 5.60,
		"seedance-2.0-mini": 3.50,
	}

	for model, list := range listUSD {
		t.Run(model, func(t *testing.T) {
			entry, ok := CatalogEntryFor(model)
			require.True(t, ok, "%s is missing from the catalog, so the relay refuses it", model)

			// Token-billed, like the supplier bills us. A per-second price here
			// would have nothing on the supplier side to reconcile against.
			require.Zero(t, entry.PerCallUSD, "%s must stay token-billed", model)
			require.Empty(t, entry.PriceUnit, "%s must stay token-billed", model)

			assert.InDelta(t, list, entry.InputUSD, 1e-9, "%s input is not the vendor's list price", model)
			assert.InDelta(t, list, entry.OutputUSD, 1e-9,
				"%s: the vendor charges one rate for input and output", model)
		})
	}
}
