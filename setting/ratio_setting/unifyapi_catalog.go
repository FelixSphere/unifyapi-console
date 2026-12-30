package ratio_setting

// UNIFYAPI-FORK: the pricing baseline.
//
// Upstream (new-api) keeps its baseline as raw billing ratios in
// defaultModelRatio & friends, spread across five parallel maps keyed by model
// name. That shape has two problems we hit in production:
//
//  1. A ratio is not a price. "2.5" only means $5/1M once you know the
//     USD == 500 quota convention, so a typo (0.2125 for 2.5) reads as
//     plausible and shipped an 11.8x underprice on claude-opus-4-8.
//  2. Nothing tied a ratio back to what the vendor actually charges, so no
//     check could ever say the baseline was stale.
//
// So the fork's baseline is a single table of OFFICIAL VENDOR LIST PRICES in
// USD per 1M tokens -- the number the vendor publishes, nothing else. Every
// billing ratio is derived from it. Customer discounts are NOT expressed here:
// a per-model discount lives in ModelDiscount (unifyapi_discount.go) and a
// per-group one in GroupRatio, so a model has exactly one price basis and every
// discount is visible in its own table.
//
//	customer price = official list price  x  model discount  x  group ratio
//
// Vendor + UpstreamModel point at the models.dev id this row was taken from,
// which is what makes the baseline checkable: scripts/pricing-drift re-fetches
// models.dev and diffs it against this table. Entries marked Unverified have no
// models.dev listing (retired model, non-standard name, or per-second video
// billing) -- they carry the price that was live when the table was written and
// the drift check reports them every run so they cannot rot silently.
//
// To add a model: add a row here, run `go run ./scripts/gen-pricing-seed` to
// regenerate seed-pricing.sql, and reseed. Do not hand-edit ratios in the admin
// UI -- see docs/PRICING-AND-DISCOUNTS.md.

// PricingSnapshotDate is the day the official prices below were last verified
// against models.dev. scripts/pricing-drift compares against it.
const PricingSnapshotDate = "2026-10-30"

// CatalogEntry is one model's official vendor list price. Prices are USD per
// 1M tokens, exactly as the vendor publishes them. A zero CacheReadUSD or
// CacheWriteUSD means the vendor publishes no such price for this model.
type CatalogEntry struct {
	Model         string
	Vendor        string // models.dev provider id; "" when unlisted
	UpstreamModel string // models.dev model id, when it differs from Model
	InputUSD      float64
	OutputUSD     float64
	CacheReadUSD  float64
	CacheWriteUSD float64
	Unverified    bool // no models.dev listing; needs a manual quote

	// CacheWrite1hUSD is Anthropic's 1-hour cache write price. Only a model on
	// a billing expression needs it: the ratio path derives the 1-hour rate
	// from CacheWriteUSD (relay/helper/price.go), but an expression has no term
	// for 1-hour writes unless one is generated, and would bill them at zero.
	CacheWrite1hUSD float64

	// FreeOutput marks a model whose vendor meters no output tokens at all, so
	// OutputUSD of zero is the real price rather than a missing one. It exists
	// because the catalog otherwise rejects a zero or below-input output price,
	// a rule that caught transposed pairs for every model until a decision-only
	// model arrived. Setting it is a claim about the vendor, not a discount:
	// use it only where the vendor bills input alone.
	FreeOutput bool

	// AdminAdded marks a price typed into the console rather than compiled in --
	// see unifyapi_extra_models.go. It flows through to the pricing page and the
	// drift checker because nobody is watching these for vendor price changes,
	// and a price with no provenance must never look like one that has it.
	AdminAdded bool

	// QuoteSource and QuoteDate record a price read directly off the vendor's own
	// price list, by hand, on a date. They exist because models.dev is an
	// aggregator and aggregators lag: on 2026-08-30 it still carried DeepSeek's
	// pre-August prices, seventeen days after DeepSeek raised them, so
	// pricing-drift reported "no drift" on two models we were selling below cost.
	//
	// A dated direct quote therefore OUTRANKS the feed. When they disagree, the
	// drift checker reports the feed as stale rather than the catalog as wrong --
	// see scripts/pricing-drift. Clear both fields when the feed catches up.
	QuoteSource string
	QuoteDate   string // YYYY-MM-DD

	// PerCallUSD prices a model per request instead of per token (image and
	// video generation work this way). Zero means per-token. Set it and the model moves to quota_type 1;
	// PriceUnit distinguishes a whole request from a second of video.
	PerCallUSD float64
	PriceUnit  string // "second" for video rates; empty retains per-request billing

	// ImageRatio / AudioRatio / AudioCompletionRatio are multipliers for models
	// that bill image or audio tokens at a different rate from text. Zero means
	// "no separate rate", which is every catalogued model today.
	//
	// They live here rather than in upstream's parallel default maps so that
	// every price a model has comes from its one catalog row, and the admin
	// pricing page never lists a model UnifyAPI does not sell.
	ImageRatio           float64
	AudioRatio           float64
	AudioCompletionRatio float64

	// AudioInputUSD is the vendor's price for audio tokens inside an ordinary
	// chat request, when it differs from the text input price. Zero means
	// audio bills at the text rate, which is true for most models.
	//
	// Setting it moves the model onto a billing expression -- the flat ratio
	// maps have nowhere to put it. See unifyapi_billing_expr.go.
	AudioInputUSD float64

	// ContextTier is the vendor's price above a context-length threshold, for
	// models that charge more for long inputs. Nil for a flat-priced model.
	ContextTier *ContextTier
}

// UpstreamID is the models.dev model id this row was priced from.
func (e CatalogEntry) UpstreamID() string {
	if e.UpstreamModel != "" {
		return e.UpstreamModel
	}
	return e.Model
}

// unifyapiCatalog is the complete set of models UnifyAPI prices. A model that
// is not in this table has no price and is refused at relay time; that is
// deliberate, so an unpriced model can never be served by accident.
var unifyapiCatalog = []CatalogEntry{
	// Video list prices are USD per output second; adaptors apply duration and resolution.
	// HappyHorse uses the official international (Singapore) list price.
	{Model: "wan3.0-video", PerCallUSD: 0.10, PriceUnit: "second", Unverified: true, QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-09-10"},
	{Model: "wan3.0-video-prime", PerCallUSD: 0.14, PriceUnit: "second", Unverified: true, QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-09-10"},
	{Model: "happyhorse-1.1-t2v", Vendor: "", PerCallUSD: 0.14, PriceUnit: "second", Unverified: true, QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-09-10"},
	{Model: "happyhorse-1.1-i2v", Vendor: "", PerCallUSD: 0.14, PriceUnit: "second", Unverified: true, QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-09-10"},
	{Model: "happyhorse-1.1-r2v", Vendor: "", PerCallUSD: 0.14, PriceUnit: "second", Unverified: true, QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-09-10"},
	// $0.08 was MiniMax's own list, and it is also exactly what our supplier
	// charges us (FlatKey, Seedance2.0 Official group, ratio 1x, read signed-in
	// 2026-10-16). Selling at list earned nothing and every discount sold below
	// cost. $0.10 restores the floor: 20% at list, 5.9% at 0.85.
	{Model: "MiniMax-H3", Vendor: "", PerCallUSD: 0.10, PriceUnit: "second", Unverified: true, QuoteSource: "https://console.flatkey.ai/available-models", QuoteDate: "2026-10-16"},
	{Model: "MiniMax-H3-Max", Vendor: "", PerCallUSD: 0.08, PriceUnit: "second", Unverified: true, QuoteSource: "https://platform.minimax.io/docs/guides/pricing-paygo", QuoteDate: "2026-09-10"},
	// Seedance 2.0 shipped unpriced, and unpriced means the relay refuses it:
	// four models advertised in Model Square that no customer could buy.
	//
	// FlatKey, our supplier, quotes seedance-2.0 and seedance-2.0-pro at ratio
	// 3.5 = $7.00/M (read 2026-10-17). That is exactly BytePlus's own list for
	// the 480p/720p no-video tier, so FlatKey resells Seedance at 1x list -- the
	// same 1x relationship already recorded for MiniMax-H3 above.
	//
	// FlatKey has NOT priced -fast or -mini: both carry its 37.5 NOT-PRICED
	// sentinel, which is not a quote (see supply/README.md). Their cost is taken
	// as BytePlus list on that proven 1x relationship, using BytePlus's no-video
	// rate, the higher of its two tiers.
	//
	// The rows are BytePlus's own list price for 480p/720p without video input
	// (operator decision, 2026-12-30; they used to be list / 0.8). Unlike 2.5
	// these stay token-billed. A task reserves the tokens of the requested video
	// and settles on the tokens the upstream reports, on the sora/FlatKey and the
	// BytePlus adaptor alike (relay/channel/task/doubao/seedance_billing.go).
	// 2.0 and 2.0-pro multiply the row by the list rate of the requested
	// resolution: $7.70 at 1080p, $4.00 at 4k. Those rates are in
	// seedance20RateRatio there; change them together with these rows.
	//
	// We publish "seedance2.0-pro" without the hyphen that FlatKey's
	// "seedance-2.0-pro" carries. The catalog has to key on the name we publish.
	{Model: "seedance-2.0", Vendor: "", InputUSD: 7.00, OutputUSD: 7.00, Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},
	{Model: "seedance2.0-pro", Vendor: "", InputUSD: 7.00, OutputUSD: 7.00, Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},
	{Model: "seedance-2.0-fast", Vendor: "", InputUSD: 5.60, OutputUSD: 5.60, Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},
	{Model: "seedance-2.0-mini", Vendor: "", InputUSD: 3.50, OutputUSD: 3.50, Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},

	// seedance 2.5 is billed PER SECOND of generated video, and the second's
	// price depends on the output resolution. The October quote ($0.084/s off
	// FlatKey's console, sold at $0.105) turned out to be the 480p price. On
	// 2026-12-17 FlatKey's list was 480p $0.1028/s, 720p $0.23112/s and 1080p
	// $0.56862/s. The row carries the 720p second; the sora adaptor multiplies
	// it by the requested resolution (flatkeySeedanceResolutionRatio). Requests
	// with a reference video may be cheaper upstream; they are billed as text.
	{Model: "seedance-2.5", Vendor: "", PerCallUSD: 0.23112, PriceUnit: "second", Unverified: true, QuoteSource: "FlatKey list for a 720p 5 s task", QuoteDate: "2026-12-17"},
	{Model: "doubao-seedance-2-5-260628", Vendor: "", PerCallUSD: 0.23112, PriceUnit: "second", Unverified: true, QuoteSource: "FlatKey list for a 720p 5 s task", QuoteDate: "2026-12-17"},
	{Model: "dreamina-seedance-2-5-260628", Vendor: "", PerCallUSD: 0.23112, PriceUnit: "second", Unverified: true, QuoteSource: "FlatKey list for a 720p 5 s task", QuoteDate: "2026-12-17"},
	// Same unit as 2.5: the 720p 16:9 second, which is 21600 tokens at BytePlus's
	// list rate without video input ($11.70, $4.70 and $7.00 per million).
	{Model: "seedance-2.6", Vendor: "", PerCallUSD: 0.25272, PriceUnit: "second", Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},
	{Model: "seedance-2.6-flash", Vendor: "", PerCallUSD: 0.10152, PriceUnit: "second", Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},
	{Model: "seedance-2.5-flash", Vendor: "", PerCallUSD: 0.1512, PriceUnit: "second", Unverified: true, QuoteSource: "https://docs.byteplus.com/en/docs/ModelArk/model-pricing", QuoteDate: "2026-12-28"},

	// ---- unlisted vendor ----
	{Model: "nano-banana-pro-preview", Vendor: "google", UpstreamModel: "gemini-3-pro-image", InputUSD: 2, OutputUSD: 120, CacheReadUSD: 0, CacheWriteUSD: 0},

	// ---- Anthropic ----
	{Model: "claude-fable-5", Vendor: "anthropic", InputUSD: 10, OutputUSD: 50, CacheReadUSD: 1, CacheWriteUSD: 12.5},
	{Model: "claude-fable-5.1", Vendor: "anthropic", UpstreamModel: "claude-fable-5-1", InputUSD: 10, OutputUSD: 50, CacheReadUSD: 0.25, CacheWriteUSD: 12.5,
		QuoteSource: "https://www.anthropic.com/claude/fable", QuoteDate: "2026-09-01"},
	{Model: "claude-haiku-4-5-20251001", Vendor: "anthropic", InputUSD: 1, OutputUSD: 5, CacheReadUSD: 0.1, CacheWriteUSD: 1.25},
	// The undated alias Anthropic (and FlatKey) also serve; same price, same models.dev row.
	{Model: "claude-haiku-4-5", Vendor: "anthropic", UpstreamModel: "claude-haiku-4-5-20251001", InputUSD: 1, OutputUSD: 5, CacheReadUSD: 0.1, CacheWriteUSD: 1.25},
	// Haiku 5.5 is tiered by prompt length: prompts over 100K tokens cost 5x
	// across the board. Until 2026-11-09 only the base tier was carried, so
	// every long prompt billed at a fifth of Anthropic's price.
	{Model: "claude-haiku-5-5", Vendor: "", InputUSD: 0.1, OutputUSD: 0.5, CacheReadUSD: 0.01, CacheWriteUSD: 0.125, CacheWrite1hUSD: 0.2, Unverified: true,
		ContextTier: &ContextTier{ThresholdTokens: 100000, InputUSD: 0.5, OutputUSD: 2.5, CacheReadUSD: 0.05, CacheWriteUSD: 0.625, CacheWrite1hUSD: 1},
		QuoteSource: "https://platform.claude.com/docs/en/about-claude/pricing (up to 100K tokens: $0.10 in / $0.125 5m write / $0.20 1h write / $0.01 hit / $0.50 out; over 100K: $0.50 / $0.625 / $1 / $0.05 / $2.50)", QuoteDate: "2026-11-08"},
	// Sonnet 5.5 keeps Sonnet 5's $2 / $10 but, like Opus 5.5, prices cache
	// hits at 0.05x input ($0.10), not the 0.1x of Sonnet 5 ($0.20).
	{Model: "claude-sonnet-5-5", Vendor: "", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.1, CacheWriteUSD: 2.5, Unverified: true,
		QuoteSource: "https://platform.claude.com/docs/en/about-claude/pricing ($2 in / $10 out per 1M; 5m cache write $2.50; cache hit $0.10 = 0.05x input)", QuoteDate: "2026-10-13"},
	{Model: "claude-opus-4-5", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25, CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
	{Model: "claude-opus-4-6", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25, CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
	{Model: "claude-opus-4-7", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25, CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
	{Model: "claude-opus-4-8", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25, CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
	{Model: "claude-opus-5", Vendor: "anthropic", InputUSD: 5, OutputUSD: 25, CacheReadUSD: 0.5, CacheWriteUSD: 6.25},
	// Opus 5.5 is the first Opus to come in UNDER the tier's long-standing
	// $5/$25, and it also breaks the 0.1x cached-read rule the whole Opus line
	// has used: Anthropic prices its cache hits at 0.05x input ($0.20), which
	// is why this row carries a quote. Cache write is the ordinary 1.25x
	// 5-minute rate. models.dev has not picked the model up yet, so the row is
	// Unverified and, per ValidateCatalog, names no vendor until it does.
	{Model: "claude-opus-5-5", Vendor: "", InputUSD: 4, OutputUSD: 20, CacheReadUSD: 0.2, CacheWriteUSD: 5, Unverified: true,
		QuoteSource: "https://platform.claude.com/docs/en/about-claude/pricing ($4 in / $20 out per 1M; 5m cache write $5; cache hits $0.20 = 0.05x input)", QuoteDate: "2026-09-22"},
	{Model: "claude-sonnet-4-5", Vendor: "anthropic", InputUSD: 3, OutputUSD: 15, CacheReadUSD: 0.3, CacheWriteUSD: 3.75},
	{Model: "claude-sonnet-4-6", Vendor: "anthropic", InputUSD: 3, OutputUSD: 15, CacheReadUSD: 0.3, CacheWriteUSD: 3.75},
	{Model: "claude-sonnet-5", Vendor: "anthropic", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.2, CacheWriteUSD: 2.5},

	// ---- OpenAI ----
	{Model: "gpt-4.1-mini", Vendor: "openai", InputUSD: 0.4, OutputUSD: 1.6, CacheReadUSD: 0.1, CacheWriteUSD: 0},
	{Model: "gpt-4o", Vendor: "openai", InputUSD: 2.5, OutputUSD: 10, CacheReadUSD: 1.25, CacheWriteUSD: 0},
	{Model: "gpt-4o-mini", Vendor: "openai", InputUSD: 0.15, OutputUSD: 0.6, CacheReadUSD: 0.075, CacheWriteUSD: 0},
	{Model: "gpt-5", Vendor: "openai", InputUSD: 1.25, OutputUSD: 10, CacheReadUSD: 0.125, CacheWriteUSD: 0,
		QuoteSource: "https://models.dev/api.json (openai/gpt-5)", QuoteDate: "2026-08-30"},
	{Model: "gpt-5-mini", Vendor: "openai", InputUSD: 0.25, OutputUSD: 2, CacheReadUSD: 0.025, CacheWriteUSD: 0},
	// The 272k tier is OpenAI's published long-context price (read 2026-10-30).
	// Production billed it through a hand-written expression until the catalog
	// took over every expression on a catalogued model.
	{Model: "gpt-5.4", Vendor: "openai", InputUSD: 2.5, OutputUSD: 15, CacheReadUSD: 0.25, CacheWriteUSD: 0,
		QuoteSource: "https://models.dev/api.json (openai/gpt-5.4)", QuoteDate: "2026-08-30",
		ContextTier: &ContextTier{ThresholdTokens: 272000, InputUSD: 5, OutputUSD: 22.5, CacheReadUSD: 0.5}},
	// Served by channel 186 and previously uncatalogued, so its upstream cost
	// modelled as zero.
	//
	// Carries its 272k context tier so the catalog owns this model's billing
	// expression. Without one, a hand-written expression copied from gpt-5.5
	// ($5/$30) survived every rebuild and billed 25% over list on input and 50%
	// over on output, while the console displayed $4/$20.
	{Model: "gpt-5.6-sol", Vendor: "openai", InputUSD: 4, OutputUSD: 20, CacheReadUSD: 0.4, CacheWriteUSD: 5,
		QuoteSource: "https://developers.openai.com/api/docs/pricing (gpt-5.6-sol)", QuoteDate: "2026-10-17",
		ContextTier: &ContextTier{ThresholdTokens: 272000, InputUSD: 8, OutputUSD: 30, CacheReadUSD: 0.8, CacheWriteUSD: 10}},
	// Standard tier. OpenAI also publishes a higher band above a 272k context
	// ($20/$75); the catalog carries one price per model, and the standard tier
	// is what the relay bills, so that is what is recorded here.
	//
	// Unlike the rest of the OpenAI range this one has a published cache-write
	// price, so it is the first OpenAI model whose cost depends on
	// CacheWriteUSD being honoured.
	{Model: "gpt-6-astra", Vendor: "openai", InputUSD: 10, OutputUSD: 50, CacheReadUSD: 1, CacheWriteUSD: 12.5,
		QuoteSource: "https://models.dev/api.json (openai/gpt-6-astra)", QuoteDate: "2026-09-11"},
	{Model: "gpt-image-2", Vendor: "openai", InputUSD: 5, OutputUSD: 30, CacheReadUSD: 1.25, CacheWriteUSD: 0},
	// Added 2026-10-13 from OpenAI's pricing page (standard tier). All are
	// newer than the pinned models.dev fixture, so they are manual quotes.
	// Cache reads are 0.1x input throughout except gpt-6.1-sol (0.05x).
	{Model: "gpt-5.1", Vendor: "", InputUSD: 1.25, OutputUSD: 10, CacheReadUSD: 0.125, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($1.25 in / $0.125 cached / $10 out per 1M)", QuoteDate: "2026-10-13"},
	{Model: "gpt-5.4-mini", Vendor: "", InputUSD: 0.75, OutputUSD: 4.5, CacheReadUSD: 0.075, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($0.75 in / $0.075 cached / $4.50 out per 1M)", QuoteDate: "2026-10-13"},
	{Model: "gpt-5.4-nano", Vendor: "", InputUSD: 0.2, OutputUSD: 1.25, CacheReadUSD: 0.02, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($0.20 in / $0.02 cached / $1.25 out per 1M)", QuoteDate: "2026-10-13"},
	// gpt-5.5, gpt-5.6-luna and gpt-5.6-terra carry OpenAI's 272k tier, and
	// luna and terra its 30-minute cache-write price (read 2026-10-30).
	{Model: "gpt-5.5", Vendor: "", InputUSD: 5, OutputUSD: 30, CacheReadUSD: 0.5, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($5 in / $0.50 cached / $30 out per 1M)", QuoteDate: "2026-10-13",
		ContextTier: &ContextTier{ThresholdTokens: 272000, InputUSD: 10, OutputUSD: 45, CacheReadUSD: 1}},
	{Model: "gpt-5.6-luna", Vendor: "", InputUSD: 0.2, OutputUSD: 1.2, CacheReadUSD: 0.02, CacheWriteUSD: 0.25, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($0.20 in / $0.02 cached / $0.25 30m cache write / $1.20 out per 1M)", QuoteDate: "2026-10-30",
		ContextTier: &ContextTier{ThresholdTokens: 272000, InputUSD: 0.4, OutputUSD: 1.8, CacheReadUSD: 0.04, CacheWriteUSD: 0.5}},
	{Model: "gpt-5.6-terra", Vendor: "", InputUSD: 2, OutputUSD: 12, CacheReadUSD: 0.2, CacheWriteUSD: 2.5, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($2 in / $0.20 cached / $2.50 30m cache write / $12 out per 1M)", QuoteDate: "2026-10-30",
		ContextTier: &ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 18, CacheReadUSD: 0.4, CacheWriteUSD: 5}},
	{Model: "gpt-6-luna", Vendor: "", InputUSD: 0.1, OutputUSD: 0.5, CacheReadUSD: 0.01, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($0.10 in / $0.01 cached / $0.50 out per 1M)", QuoteDate: "2026-10-13"},
	{Model: "gpt-6-sol", Vendor: "", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.2, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($2 in / $0.20 cached / $10 out per 1M)", QuoteDate: "2026-10-13"},
	{Model: "gpt-6.1-sol", Vendor: "", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.1, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://developers.openai.com/api/docs/pricing ($2 in / $0.10 cached / $10 out per 1M; cache 0.05x, unlike gpt-6-sol)", QuoteDate: "2026-10-13"},

	// ---- xAI ----
	// Grok is tiered by context: the prices below are the under-200K-token
	// tier; at 200K and above xAI doubles every column. Base tier only, as
	// for every other tiered vendor here.
	{Model: "grok-4.6", Vendor: "", InputUSD: 2, OutputUSD: 6, CacheReadUSD: 0.5, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://docs.x.ai/docs/models (<200K tokens: $2 in / $0.50 cached / $6 out per 1M)", QuoteDate: "2026-10-13"},
	{Model: "grok-4.7", Vendor: "", InputUSD: 2, OutputUSD: 6, CacheReadUSD: 0.5, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://docs.x.ai/docs/models (<200K tokens: $2 in / $0.50 cached / $6 out per 1M)", QuoteDate: "2026-10-13"},

	// ---- Moonshot ----
	// Moonshot retired kimi-k2.5 from its published list -- it is gone from
	// models.dev's moonshotai provider, which now carries only k2.6, k2.7-code,
	// k2.7-code-highspeed and k3. We still sell it and customers still call it
	// (111 billed requests, 4 in the last seven days), served through two
	// enabled channels, so dropping the row would send live traffic to the 37.5
	// fallback and get it refused.
	//
	// Unverified rather than removed, therefore: the price below is the last
	// published one and it keeps billing exactly as before, but nothing can
	// check it any more. Vendor is cleared because the catalog's invariant is
	// Unverified <=> no vendor -- a named vendor asserts "models.dev can verify
	// this", which is now false. Only a human re-reading Moonshot's pricing page
	// can catch the next change, or the model should be withdrawn.
	{Model: "kimi-k2.5", Vendor: "", InputUSD: 0.6, OutputUSD: 3, CacheReadUSD: 0.1, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://platform.moonshot.ai/docs/pricing (retired from the published list; last known price)", QuoteDate: "2026-09-07"},
	{Model: "kimi-k2.6", Vendor: "moonshotai", InputUSD: 0.95, OutputUSD: 4, CacheReadUSD: 0.16, CacheWriteUSD: 0},
	{Model: "kimi-k3", Vendor: "moonshotai", InputUSD: 3, OutputUSD: 15, CacheReadUSD: 0.3, CacheWriteUSD: 3},
	{Model: "kimi-k3.1-pro", Vendor: "", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.2, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://platform.moonshot.ai/docs/pricing (live models.dev moonshotai/kimi-k3.1-pro, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},

	// ---- 智谱 ----
	// Priced off Z.AI's INTERNATIONAL list (docs.z.ai/guides/overview/pricing,
	// api.z.ai; models.dev provider "zai"), read 2026-11-15. Operator decision
	// the same day: UnifyAI is an international company and sells at the
	// international price, never at the mainland one. These rows previously used
	// models.dev "zhipuai", which is open.bigmodel.cn -- the mainland CNY list,
	// converted and tiered at 32K input -- and that is 15-40% below what our
	// supplier bills: FlatKey charges 0.70 of the Z.AI international list
	// (measured on its usage meter 2026-11-15: glm-5 and glm-5.1 to the token),
	// so glm-5 and glm-5.1 were sold below cost at the default group ratio.
	// The international list has no context tier, so none is modelled here.
	// Cached-input storage is "limited-time free", hence CacheWriteUSD 0.
	{Model: "glm-4.7", Vendor: "zai", InputUSD: 0.6, OutputUSD: 2.2, CacheReadUSD: 0.11, CacheWriteUSD: 0},
	{Model: "glm-5", Vendor: "zai", InputUSD: 1, OutputUSD: 3.2, CacheReadUSD: 0.2, CacheWriteUSD: 0},
	// glm-5-turbo is not on docs.z.ai's pricing page, so it stays Unverified
	// (the drift report keeps printing it). Z.AI's API does serve it, and both
	// models.dev "zai" and OpenRouter's z-ai listing quote $1.20 / $4.00 /
	// $0.24, read 2026-11-15; FlatKey's list is the same. It used to carry the
	// mainland CNY 7 / 26 / 1.8 tier at 6.9 CNY/USD.
	{Model: "glm-5-turbo", Vendor: "", InputUSD: 1.2, OutputUSD: 4, CacheReadUSD: 0.24, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://models.dev provider zai (api.z.ai) + openrouter.ai/z-ai/glm-5-turbo; not on docs.z.ai's pricing page", QuoteDate: "2026-11-15"},
	{Model: "glm-5.1", Vendor: "zai", InputUSD: 1.4, OutputUSD: 4.4, CacheReadUSD: 0.26, CacheWriteUSD: 0},
	{Model: "glm-5.2", Vendor: "zai", InputUSD: 1.4, OutputUSD: 4.4, CacheReadUSD: 0.26, CacheWriteUSD: 0},
	{Model: "glm-5.3", Vendor: "zai", InputUSD: 1.4, OutputUSD: 4.4, CacheReadUSD: 0.26, CacheWriteUSD: 0},

	// ---- Google ----
	{Model: "gemini-2.5-flash", Vendor: "google", InputUSD: 0.3, OutputUSD: 2.5, CacheReadUSD: 0.03, CacheWriteUSD: 0, AudioInputUSD: 1.0},
	{Model: "gemini-2.5-flash-image", Vendor: "google", InputUSD: 0.3, OutputUSD: 30, CacheReadUSD: 0.075, CacheWriteUSD: 0},
	{Model: "gemini-2.5-flash-lite", Vendor: "google", InputUSD: 0.1, OutputUSD: 0.4, CacheReadUSD: 0.01, CacheWriteUSD: 0, AudioInputUSD: 0.3},
	{Model: "gemini-2.5-pro", Vendor: "google", InputUSD: 1.25, OutputUSD: 10, CacheReadUSD: 0.125, CacheWriteUSD: 0,
		ContextTier: &ContextTier{ThresholdTokens: 200000, InputUSD: 2.5, OutputUSD: 15, CacheReadUSD: 0.25}},
	{Model: "gemini-3-flash-preview", Vendor: "google", InputUSD: 0.5, OutputUSD: 3, CacheReadUSD: 0.05, CacheWriteUSD: 0, AudioInputUSD: 1.0},
	{Model: "gemini-3-pro-image", Vendor: "google", InputUSD: 2, OutputUSD: 120, CacheReadUSD: 0, CacheWriteUSD: 0},
	{Model: "gemini-3.1-flash-image", Vendor: "google", InputUSD: 0.5, OutputUSD: 60, CacheReadUSD: 0, CacheWriteUSD: 0},
	{Model: "gemini-3.1-flash-lite", Vendor: "", InputUSD: 0.25, OutputUSD: 1.5, CacheReadUSD: 0.025, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (live models.dev google/gemini-3.1-flash-lite, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	// Nano Banana 2 Lite. Google quotes TWO output rates for every image model
	// -- text/thinking tokens and image tokens -- and this row carries the
	// IMAGE rate ($30.00/1M, "equivalent to $0.0336 per 1K resolution image"),
	// which is the convention the three image rows above already follow:
	// 3-pro-image 120 not 12, 3.1-flash-image 60 not 3.
	//
	// That deliberately overcharges the text/thinking tokens of an image
	// request rather than undercharging its image tokens. Splitting the two
	// needs a billing expression, not a flat row; until then this errs the
	// safe way. Google publishes no cache price for it.
	{Model: "gemini-3.1-flash-lite-image", Vendor: "", InputUSD: 0.25, OutputUSD: 30, CacheReadUSD: 0, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (image output rate; $1.50/1M for text and thinking)", QuoteDate: "2026-09-10"},
	{Model: "gemini-3.1-flash-lite-preview", Vendor: "google", InputUSD: 0.25, OutputUSD: 1.5, CacheReadUSD: 0.025, CacheWriteUSD: 0, AudioInputUSD: 0.5},
	{Model: "gemini-3.1-pro-preview", Vendor: "google", InputUSD: 2, OutputUSD: 12, CacheReadUSD: 0.2, CacheWriteUSD: 0,
		ContextTier: &ContextTier{ThresholdTokens: 200000, InputUSD: 4, OutputUSD: 18, CacheReadUSD: 0.4}},
	{Model: "gemini-3.1-pro-preview-customtools", Vendor: "google", InputUSD: 2, OutputUSD: 12, CacheReadUSD: 0.2, CacheWriteUSD: 0,
		ContextTier: &ContextTier{ThresholdTokens: 200000, InputUSD: 4, OutputUSD: 18, CacheReadUSD: 0.4}},
	// gemini-3.7-flash and gemini-3.8-flash are on PROMOTIONAL pricing.
	//
	// Google lists $0.75 in / $3.75 out / $0.075 cached "through December 31,
	// 2026", then "$1.50 / $7.50 / $0.15 starting January 1, 2027" -- a
	// doubling, already published, with a date on it. The promotional figure is
	// the official price today, so it is what we sell at today; but nothing
	// about a price in a Go file expires by itself, and on 2027-01-01 our cost
	// doubles while the catalogue keeps quoting half of it.
	//
	// TestPromotionalPricesHaveNotExpired fails from 2026-12-15 so this cannot
	// be forgotten. When it does: set both rows to 1.5 / 7.5 / 0.15 and move
	// the deadline, or drop the models.
	{Model: "gemini-3.8-flash", Vendor: "", InputUSD: 0.75, OutputUSD: 3.75, CacheReadUSD: 0.075, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (promotional through 2026-12-31; $1.50/$7.50 from 2027-01-01)", QuoteDate: "2026-09-10"},
	{Model: "gemini-3.7-flash", Vendor: "", InputUSD: 0.75, OutputUSD: 3.75, CacheReadUSD: 0.075, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (promotional through 2026-12-31; $1.50/$7.50 from 2027-01-01)", QuoteDate: "2026-09-10"},
	// Vendor is deliberately blank: the pinned models.dev fixture (2026-09-02)
	// predates this model, so the drift checker cannot verify it and would
	// report it as retired. Unverified + a dated quote off Google's own page is
	// the designed way to say "priced from the vendor, not the aggregator".
	// Clear the flag and set Vendor: "google" once the fixture is refreshed.
	{Model: "gemini-3.5-flash", Vendor: "", InputUSD: 1.5, OutputUSD: 9, CacheReadUSD: 0.15, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing", QuoteDate: "2026-09-08"},
	{Model: "gemini-3.5-flash-lite", Vendor: "", InputUSD: 0.3, OutputUSD: 2.5, CacheReadUSD: 0.03, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (live models.dev google/gemini-3.5-flash-lite, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	{Model: "gemini-3.6-flash", Vendor: "", InputUSD: 0.75, OutputUSD: 3.75, CacheReadUSD: 0.075, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (live models.dev google/gemini-3.6-flash, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	{Model: "gemini-4-argon", Vendor: "", InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.1, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://ai.google.dev/gemini-api/docs/pricing (live models.dev google/gemini-4-argon, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	{Model: "gemini-flash-latest", Vendor: "google", InputUSD: 0.75, OutputUSD: 3.75, CacheReadUSD: 0.075, CacheWriteUSD: 0},
	{Model: "gemini-pro-latest", Vendor: "google", UpstreamModel: "gemini-3.1-pro-preview", InputUSD: 2, OutputUSD: 12, CacheReadUSD: 0.2, CacheWriteUSD: 0},

	// ---- MiniMax ----
	{Model: "MiniMax-M2.5", Vendor: "minimax", InputUSD: 0.3, OutputUSD: 1.2, CacheReadUSD: 0.03, CacheWriteUSD: 0.375},
	{Model: "MiniMax-M2.7", Vendor: "minimax", InputUSD: 0.3, OutputUSD: 1.2, CacheReadUSD: 0.06, CacheWriteUSD: 0.375},

	// ---- 阿里巴巴 ----
	{Model: "qwen3.5-27b", Vendor: "alibaba", InputUSD: 0.3, OutputUSD: 2.4, CacheReadUSD: 0, CacheWriteUSD: 0},
	{Model: "qwen3.5-35b-a3b", Vendor: "alibaba", InputUSD: 0.25, OutputUSD: 2, CacheReadUSD: 0, CacheWriteUSD: 0},
	{Model: "qwen3.5-397b-a17b", Vendor: "alibaba", InputUSD: 0.6, OutputUSD: 3.6, CacheReadUSD: 0, CacheWriteUSD: 0},
	// Confirmed against Alibaba's own Singapore price list: $0.1 in / $0.4 out,
	// one flat 0-1M bracket. Still Unverified because models.dev does not carry
	// it, so only a human re-reading that page can catch the next change.
	// CacheReadUSD is a local estimate -- Alibaba publishes no separate cache
	// rate for this model.
	{Model: "qwen3.5-flash", Vendor: "", InputUSD: 0.1, OutputUSD: 0.4, CacheReadUSD: 0.05, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing", QuoteDate: "2026-08-30"},
	// Alibaba supports only explicit context caching on qwen3.5-plus (no
	// implicit cache in Singapore): a hit bills at 10% of input and creating
	// the cache at 125%. models.dev carries no cache price for it, so the
	// quote holds the cache rates until the feed catches up.
	{Model: "qwen3.5-plus", Vendor: "alibaba", InputUSD: 0.4, OutputUSD: 2.4, CacheReadUSD: 0.04, CacheWriteUSD: 0.5,
		QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/context-cache (Singapore explicit cache: hit 10% / creation 125% of the $0.4 input)", QuoteDate: "2026-11-08"},
	{Model: "qwen3.6-max-preview", Vendor: "alibaba", InputUSD: 1.3, OutputUSD: 7.8, CacheReadUSD: 0.13, CacheWriteUSD: 1.625},
	{Model: "qwen3.6-plus", Vendor: "alibaba", InputUSD: 0.5, OutputUSD: 3, CacheReadUSD: 0.05, CacheWriteUSD: 0.625,
		ContextTier: &ContextTier{ThresholdTokens: 256000, InputUSD: 2, OutputUSD: 6, CacheReadUSD: 0.2, CacheWriteUSD: 2.5}},
	{Model: "qwen3.7-max", Vendor: "alibaba", InputUSD: 2.5, OutputUSD: 7.5, CacheReadUSD: 0.5, CacheWriteUSD: 3.125},
	{Model: "qwen3.7-plus", Vendor: "alibaba", InputUSD: 0.4, OutputUSD: 1.6, CacheReadUSD: 0.08, CacheWriteUSD: 0.5,
		ContextTier: &ContextTier{ThresholdTokens: 256000, InputUSD: 1.2, OutputUSD: 4.8, CacheReadUSD: 0.24, CacheWriteUSD: 1.5}},
	{Model: "qwen3.7-flash", Vendor: "", InputUSD: 0.03, OutputUSD: 0.13, CacheReadUSD: 0.006, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing (live models.dev alibaba/qwen3.7-flash, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	{Model: "qwen3.8-max", Vendor: "alibaba", InputUSD: 2, OutputUSD: 6, CacheReadUSD: 0.25, CacheWriteUSD: 2.5},
	{Model: "qwen3.8-omni-flash", Vendor: "", InputUSD: 0.15, OutputUSD: 0.47, CacheReadUSD: 0.016, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing (live models.dev alibaba/qwen3.8-omni-flash, read 2026-10-30; newer than the checked-in fixture)", QuoteDate: "2026-10-30"},
	{Model: "qwen3.8-flash", Vendor: "", InputUSD: 0.15, OutputUSD: 0.47, CacheReadUSD: 0.016, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://www.alibabacloud.com/help/en/model-studio/model-pricing (Singapore: $0.15 in / $0.016 cache hit / $0.47 out per 1M)", QuoteDate: "2026-10-13"},

	// ---- DeepSeek ----
	// RETIRED BY THE VENDOR -- these three have no price because they no longer
	// exist as products. DeepSeek folded V3.2 into V4 in April 2026 and retired
	// the legacy names on 2026-07-24; its price list (checked 2026-08-30) shows
	// only the v4 generation. The prices below are whatever was true before
	// that and cannot be refreshed.
	//
	// They are still advertised on production to all three groups, so they are
	// sold and then fail upstream. Delisting them is a customer-visible change
	// and needs the same review as any other repricing, which is why they are
	// still here rather than quietly deleted.
	{Model: "deepseek-v3", Vendor: "", InputUSD: 0.287, OutputUSD: 1.147, CacheReadUSD: 0, CacheWriteUSD: 0, Unverified: true},
	// deepseek-v3.2 was the one row of the three that LOST money on every
	// request, measured against the supplier's own published price rather than
	// inferred: FlatKey bills us $0.2261 in / $0.3774 out, and we were selling
	// at $0.18 / $0.35 -- under cost on BOTH token types, so no input/output
	// mix made it profitable.
	//
	// Repriced to FlatKey's rate divided by 0.85, which is the same 15% margin
	// every other DeepSeek row already carries. That 0.85 is not a guess: the
	// supplier's published price is exactly 0.85x DeepSeek's list for
	// deepseek-v4-pro, deepseek-v4-flash and deepseek-v3.2-thinking, so
	// dividing back recovers the list price this row should have had. The
	// other two rows were left alone deliberately -- v3.2-thinking already
	// sits within a cent of the same rule, and v3 is a separate decision.
	{Model: "deepseek-v3.2", Vendor: "", InputUSD: 0.266, OutputUSD: 0.444, CacheReadUSD: 0.04, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://console.flatkey.ai (supplier list $0.2261/$0.3774, / 0.85 for the 15% margin the other DeepSeek rows carry)", QuoteDate: "2026-09-25"},
	{Model: "deepseek-v3.2-thinking", Vendor: "", InputUSD: 0.29, OutputUSD: 0.43, CacheReadUSD: 0, CacheWriteUSD: 0, Unverified: true},
	// DeepSeek raised prices at 16:00 UTC on 2026-08-16 (announced 2026-08-13)
	// and moved to peak/off-peak billing, off-peak being half of peak. The PEAK
	// price is carried here deliberately: which tier a request lands in is the
	// vendor's clock, not something we can know when quoting a customer, so
	// pricing off-peak would sell below cost for part of every weekday.
	// deepseek-v4-flash is a LEGACY name. DeepSeek's page, read 2026-11-16:
	// "The legacy names deepseek-v4-flash and deepseek-v4-flash-vision-exp are
	// still accepted, but the corresponding models have been retired, their
	// requests are served by the DeepSeek-V4.1-Flash-1017 model and billed at
	// the Flash price." So it sells at the deepseek-flash peak price; the old
	// V4 Flash price ($0.44 / $1.32 / $0.014) was 47% / 10% above the vendor's
	// own charge for this id. Operator decision 2026-11-16.
	{Model: "deepseek-v4-flash", Vendor: "deepseek", InputUSD: 0.3, OutputUSD: 1.2, CacheReadUSD: 0.006, CacheWriteUSD: 0,
		QuoteSource: "https://api-docs.deepseek.com/quick_start/pricing (peak tier; legacy id billed at the deepseek-flash price)", QuoteDate: "2026-11-16"},
	{Model: "deepseek-v4-pro", Vendor: "deepseek", InputUSD: 1.32, OutputUSD: 3.96, CacheReadUSD: 0.044, CacheWriteUSD: 0,
		QuoteSource: "https://api-docs.deepseek.com/quick_start/pricing (peak tier)", QuoteDate: "2026-08-30"},
	// DeepSeek-V4.1-Flash, released 2026-09-10. The id the vendor exposes is
	// `deepseek-flash` -- there is no "deepseek-v4.1-flash" -- so that is the
	// name sold here, and a request passes upstream unchanged. Peak tier, as
	// above: cache-hit $0.006, cache-miss $0.30, output $1.20 per 1M. Unverified
	// (and so Vendor "") only because the pinned models.dev fixture (2026-09-11)
	// does not list it yet; once the feed carries deepseek/deepseek-flash, set
	// Vendor "deepseek" and drop the flag. The price was read off the vendor's
	// own page on QuoteDate. The
	// vendor also retired V4 Flash the same day and routes the
	// `deepseek-v4-flash` id to V4.1 Flash; since 2026-11-16 that entry sells at
	// this price too.
	{Model: "deepseek-flash", Vendor: "", InputUSD: 0.3, OutputUSD: 1.2, CacheReadUSD: 0.006, CacheWriteUSD: 0, Unverified: true,
		QuoteSource: "https://api-docs.deepseek.com/quick_start/pricing (peak tier; DeepSeek-V4.1-Flash)", QuoteDate: "2026-09-17"},

	// ---- TypeSafe (System One) ----
	// Jev is a decision-only model: it returns a typed choice with calibrated
	// probabilities instead of text, so there is no autoregressive decoding and
	// NO output tokens to meter. Output is free for that mechanical reason, not
	// as a promotion -- the "free until 2026-09-25" offers circulating are
	// Vercel AI Gateway's, not TypeSafe's, and do not apply to a direct key.
	// Hence FreeOutput: a zero here is the vendor's price, not a missing one.
	//
	// The vendor's own ids are `jev-1.13.0`, with aliases `jev-latest` and
	// `jev-preview`; `jev-1.13` is the form the operator sells and the form
	// aggregators list, so a channel pointing straight at TypeSafe needs a
	// model mapping to the dotted id.
	//
	// Served by the TypeSafe channel (relay/channel/typesafe), which forwards
	// POST /v1/systemone verbatim in both directions. It is NOT a chat model:
	// a chat, embedding or rerank call to that channel is refused rather than
	// translated, because a state and typed questions cannot be guessed from
	// chat messages. A channel still has to carry the model before anyone can
	// call it.
	{Model: "jev-1.13", Vendor: "", InputUSD: 0.042, OutputUSD: 0, CacheReadUSD: 0, CacheWriteUSD: 0,
		Unverified: true, FreeOutput: true,
		QuoteSource: "https://docs.typesafe.ai/models ($42 per billion input tokens; output free)", QuoteDate: "2026-09-21"}}
