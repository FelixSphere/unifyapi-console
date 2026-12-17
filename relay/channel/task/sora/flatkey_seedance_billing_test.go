package sora

import (
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func estimateFor(t *testing.T, base, body string) map[string]float64 {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	a := &TaskAdaptor{baseURL: base}
	info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "seedance-2.5"}}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	return a.EstimateBilling(c, info)
}

func TestFlatkeySeedanceBillsTheSentResolutionAndDuration(t *testing.T) {
	const fk = "https://router.flatkey.ai"
	for name, tc := range map[string]struct {
		body       string
		seconds    float64
		resolution float64
	}{
		"defaults are 720p and 5 s":      {`{"model":"seedance-2.5","prompt":"x"}`, 5, 1},
		"size and seconds":               {`{"model":"seedance-2.5","prompt":"x","size":"1080p","seconds":"8"}`, 8, 2.4603},
		"native resolution and duration": {`{"model":"seedance-2.5","prompt":"x","content":[{"type":"text","text":"x"}],"resolution":"480p","duration":10}`, 10, 0.4448},
		"metadata resolution":            {`{"model":"seedance-2.5","prompt":"x","metadata":{"resolution":"1080p"}}`, 5, 2.4603},
		"unknown resolution bills high":  {`{"model":"seedance-2.5","prompt":"x","resolution":"2k"}`, 5, 2.4603},
	} {
		t.Run(name, func(t *testing.T) {
			got := estimateFor(t, fk, tc.body)
			require.Equal(t, map[string]float64{"seconds": tc.seconds, "resolution": tc.resolution}, got)
		})
	}

	other := estimateFor(t, "https://api.openai.com", `{"model":"seedance-2.5","prompt":"x","size":"1080p"}`)
	require.NotContains(t, other, "resolution")
}

// FlatKey's list charge for one 5 s seedance-2.5 video, read from its charge
// log on 2026-12-17 (quota / 500000, before our 0.88 supplier discount). Our
// list price for the same request must never be below it.
func TestFlatkeySeedanceListPriceCoversFlatkeyList(t *testing.T) {
	entry, ok := ratio_setting.CatalogEntryFor("seedance-2.5")
	require.True(t, ok)
	for resolution, flatkeyList := range map[string]float64{"480p": 0.514, "720p": 1.1556, "1080p": 2.8431} {
		ours := entry.PerCallUSD * 5 * flatkeySeedanceResolutionRatio[resolution]
		require.GreaterOrEqual(t, ours, flatkeyList, resolution)
		require.Less(t, ours, flatkeyList*1.001, resolution)
	}
}
