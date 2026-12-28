package doubao

import "strings"

var ModelList = []string{
	"seedance-2.6",
	"seedance-2.6-flash",
	"seedance-2.5",
	"seedance-2.5-flash",
	"doubao-seedance-2-5-260628",
	"dreamina-seedance-2-5-260628",
	"doubao-seedance-1-0-pro-250528",
	"doubao-seedance-1-0-lite-t2v",
	"doubao-seedance-1-0-lite-i2v",
	"doubao-seedance-1-5-pro-251215",
	"doubao-seedance-2-0-260128",
	"doubao-seedance-2-0-fast-260128",
}

var ChannelName = "doubao-video"

// videoPriceKey 价格表的键：输出分辨率档（全为 false 即 720p 基准档）、输入是否含视频。
// is480p 仅在 480p 单价与 720p 不同时配置，未配置时 480p 沿用基准档。
type videoPriceKey struct {
	is480p   bool
	is1080p  bool
	is4k     bool
	hasVideo bool
}

var seedance25Prices = map[videoPriceKey]float64{
	{hasVideo: false}:                10.7,
	{hasVideo: true}:                 6.4,
	{is1080p: true, hasVideo: false}: 11.7,
	{is1080p: true, hasVideo: true}:  7.0,
	{is4k: true, hasVideo: false}:    4.7,
	{is4k: true, hasVideo: true}:     2.9,
}

// videoPriceTable 各模型在不同 (输出分辨率档, 是否含视频输入) 下的供应商单价（每百万 token）。
// 同一模型的倍率只比较其表内价格，因此人民币与美元模型可以安全共存。
// 其中零值键 {720p, 不含视频} 为基准价，等于管理员应配置的 ModelRatio；
// 计费时取 实际单价/基准价 作为 OtherRatio。
var videoPriceTable = map[string]map[videoPriceKey]float64{
	// BytePlus ModelArk list price for online inference (ap-southeast-1), USD
	// per million tokens, read 2026-12-28:
	// https://docs.byteplus.com/en/docs/ModelArk/model-pricing
	"seedance-2.6": {
		{hasVideo: false}:                11.7,
		{hasVideo: true}:                 7.0,
		{is1080p: true, hasVideo: false}: 12.8,
		{is1080p: true, hasVideo: true}:  7.7,
		{is4k: true, hasVideo: false}:    5.2,
		{is4k: true, hasVideo: true}:     3.2,
	},
	// List price, not the limited-time 20% discount that ends in January 2027.
	"seedance-2.6-flash": {
		{hasVideo: false}:                4.7,
		{hasVideo: true}:                 2.8,
		{is480p: true, hasVideo: false}:  5.2,
		{is480p: true, hasVideo: true}:   3.2,
		{is1080p: true, hasVideo: false}: 4.2,
		{is1080p: true, hasVideo: true}:  2.5,
	},
	"seedance-2.5-flash": {
		{hasVideo: false}: 7.0,
		{hasVideo: true}:  4.3,
	},
	"seedance-2.5":                 seedance25Prices,
	"doubao-seedance-2-5-260628":   seedance25Prices,
	"dreamina-seedance-2-5-260628": seedance25Prices,
	"doubao-seedance-2-0-260128": {
		{hasVideo: false}:                46.0,
		{hasVideo: true}:                 28.0,
		{is1080p: true, hasVideo: false}: 51.0,
		{is1080p: true, hasVideo: true}:  31.0,
		{is4k: true, hasVideo: false}:    26.0,
		{is4k: true, hasVideo: true}:     16.0,
	},
	"doubao-seedance-2-0-fast-260128": {
		{hasVideo: false}: 37.0,
		{hasVideo: true}:  22.0,
	},
}

// GetVideoInputRatio 返回指定模型在给定输出分辨率/是否含视频输入下，相对基准价的计费倍率。
// 第二个返回值表示该模型是否配置了价格表；倍率为 1.0 时调用方可忽略该 OtherRatio。
func GetVideoInputRatio(modelName, resolution string, hasVideo bool) (float64, bool) {
	prices, ok := videoPriceTable[modelName]
	base := prices[videoPriceKey{}] // 零值键 = {720p, 不含视频} 基准价
	if !ok || base <= 0 {
		return 0, false
	}
	res := strings.ToLower(strings.TrimSpace(resolution))
	price, ok := prices[videoPriceKey{is480p: res == "480p", is1080p: res == "1080p", is4k: res == "4k", hasVideo: hasVideo}]
	if !ok && res == "480p" {
		price, ok = prices[videoPriceKey{hasVideo: hasVideo}]
	}
	if !ok {
		// 未配置的组合（如 fast 无 1080p/4k，上游会自行报错）按基准价计费即可。
		return 1.0, true
	}
	return price / base, true
}
