// Package classify decides a holding's track, asset class and FX exposure.
// Manual overrides come first; the name rules live in rules.json, not in code.
package classify

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

//go:embed rules.json
var rulesJSON []byte

type rules struct {
	KREtfIssuers     []string `json:"krEtfIssuers"`
	KRGlobalKeywords []string `json:"krGlobalKeywords"`
	KRHedgedMarkers  []string `json:"krHedgedMarkers"`
	KROpenMarkers    []string
	KRBondKeywords   []string
	KRMixedKeywords  []string
	USBondTickers    []string
	USBillTickers    []string
	USEtfTickers     []string `json:"usEtfTickers"`
	USEtfNameWords   []string `json:"usEtfNameWords"`
}

var defaultRules = func() rules {
	var r rules
	if err := json.Unmarshal(rulesJSON, &r); err != nil {
		panic("classify: bad rules.json: " + err.Error())
	}
	return r
}()

// RulesVersion changes whenever rules.json or underlyings.json does.
var RulesVersion = fmt.Sprintf("%x", sha256.Sum256(slices.Concat(rulesJSON, underlyingsJSON)))[:12]

// Key identifies a security. Build it with KeyOf so codes compare in one form.
type Key struct {
	Market domain.Market
	Code   string
}

// KeyOf normalises the code: trimmed, upper case.
func KeyOf(m domain.Market, code string) Key {
	return Key{m, strings.ToUpper(strings.TrimSpace(code))}
}

// Overrides are the user's classifications (assumptions over manual ones), keyed with KeyOf.
type Overrides map[Key]domain.Classification

// Classify applies overrides first, then the name rules for the holding's market.
func Classify(h domain.Holding, o Overrides) domain.Classification {
	if c, ok := o[KeyOf(h.Market, h.Code)]; ok {
		c.Track = c.AssetClass.Track() // track follows the asset class, never set on its own
		return c
	}
	name := strings.ToUpper(h.Name)
	if h.Market == domain.MarketKR {
		fund := slices.ContainsFunc(defaultRules.KREtfIssuers, func(issuer string) bool { return strings.HasPrefix(strings.TrimSpace(name), issuer) })
		bond := fund && containsAny(name, defaultRules.KRBondKeywords) && !containsAny(name, defaultRules.KRMixedKeywords)
		if fund && containsAny(name, defaultRules.KRGlobalKeywords) {
			fx := domain.KRWUnhedgedGlobal
			if containsAny(name, defaultRules.KRHedgedMarkers) && !containsAny(name, defaultRules.KROpenMarkers) {
				fx = domain.KRWHedgedGlobal
			}
			class := domain.KRListedGlobalETF
			if bond {
				class = domain.KRBondETF
			}
			return domain.Classification{Track: domain.KRWTrack, AssetClass: class, FxExposure: fx}
		}
		if bond {
			return domain.Classification{Track: domain.KRWTrack, AssetClass: domain.KRBondETF, FxExposure: domain.KRWPure}
		}
		return domain.Classification{Track: domain.KRWTrack, AssetClass: domain.KREquity, FxExposure: domain.KRWPure}
	}
	class := domain.USEquity
	code := KeyOf(h.Market, h.Code).Code
	if slices.Contains(defaultRules.USBondTickers, code) || slices.Contains(defaultRules.USBillTickers, code) {
		class = domain.USBondETF
	} else if slices.Contains(defaultRules.USEtfTickers, code) || containsAny(name, defaultRules.USEtfNameWords) {
		class = domain.USETF
	}
	return domain.Classification{Track: domain.USDDirectTrack, AssetClass: class, FxExposure: domain.USDDirect}
}

// containsAny reports whether upperName holds any word, compared in upper case.
func containsAny(upperName string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(upperName, strings.ToUpper(w)) })
}

// Defensive is a portfolio policy, not a guarantee of cash value. Manual group
// names cannot turn another holding into a short Treasury fund.
func Defensive(h domain.Holding, c domain.Classification) bool {
	return h.Market == domain.MarketUS && c.AssetClass == domain.USBondETF && h.Leverage != nil && h.Leverage.Equal(decimal.NewFromInt(1)) && slices.Contains(defaultRules.USBillTickers, KeyOf(h.Market, h.Code).Code)
}
