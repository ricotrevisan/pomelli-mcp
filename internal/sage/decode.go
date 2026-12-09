package sage

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	ItemTypeCampaign = 2
	ItemTypeCreative = 4

	StateReady      = "ready"
	StateGenerating = "generating"
	StateFailed     = "failed"
)

// RPCPayload is the minimal input unit decoded from passive CDP capture.
type RPCPayload struct {
	Method string
	Status int
	Body   json.RawMessage
	Error  string
}

// Business holds validated fields decoded from LabsSageService/GetBusiness.
type Business struct {
	BusinessID    string   `json:"business_id"`
	AccountID     string   `json:"account_id"`
	Status        int      `json:"status"`
	CreatedMicros string   `json:"created_micros,omitempty"`
	UpdatedMicros string   `json:"updated_micros,omitempty"`
	Name          string   `json:"name"`
	Overview      string   `json:"overview,omitempty"`
	Tagline       string   `json:"tagline,omitempty"`
	WebsiteURL    string   `json:"website_url,omitempty"`
	Fonts         []string `json:"fonts,omitempty"`
	Colors        []string `json:"colors,omitempty"`
}

// CreativePlan holds planned creative copy stored on the parent Campaign item before/alongside renders.
type CreativePlan struct {
	ImagePrompt string `json:"image_prompt,omitempty"`
	Headline    string `json:"headline,omitempty"`
	Caption     string `json:"caption,omitempty"`
	CTA         string `json:"cta,omitempty"`
}

// CampaignItem holds validated fields decoded from a type=2 BusinessItem.
type CampaignItem struct {
	BusinessID    string         `json:"business_id"`
	CampaignID    string         `json:"campaign_id"`
	CreatedMicros string         `json:"created_micros,omitempty"`
	UpdatedMicros string         `json:"updated_micros,omitempty"`
	Title         string         `json:"title,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	Brief         string         `json:"brief,omitempty"`
	CreativeIDs   []string       `json:"creative_ids,omitempty"`
	Plans         []CreativePlan `json:"plans,omitempty"`
}

// CreativeItem holds validated fields decoded from a type=4 BusinessItem.
type CreativeItem struct {
	BusinessID           string `json:"business_id"`
	CreativeID           string `json:"creative_id"`
	CreatedMicros        string `json:"created_micros,omitempty"`
	UpdatedMicros        string `json:"updated_micros,omitempty"`
	VersionID            string `json:"version_id,omitempty"`
	StatusEnum           int    `json:"status_enum,omitempty"`
	State                string `json:"state"` // ready | generating | failed
	Headline             string `json:"headline,omitempty"`
	Caption              string `json:"caption,omitempty"`
	CTA                  string `json:"cta,omitempty"`
	ImagePrompt          string `json:"image_prompt,omitempty"`
	ExpandedPrompt       string `json:"expanded_prompt,omitempty"`
	RenderedResourceID   string `json:"rendered_resource_id,omitempty"`
	RenderedMIME         string `json:"rendered_mime,omitempty"`
	BackgroundResourceID string `json:"background_resource_id,omitempty"`
	BackgroundMIME       string `json:"background_mime,omitempty"`
}

// Snapshot aggregates decoded entities from one or more passively captured RPC calls.
type Snapshot struct {
	AccountID    string                  `json:"account_id,omitempty"`
	Business     *Business               `json:"business,omitempty"`
	Campaigns    map[string]CampaignItem `json:"campaigns,omitempty"`
	Creatives    map[string]CreativeItem `json:"creatives,omitempty"`
	ItemsChecked bool                    `json:"items_checked"`
	Warnings     []string                `json:"warnings,omitempty"`
}

// CampaignCreativeView is one ordered creative inside a CampaignView.
type CampaignCreativeView struct {
	Index                int    `json:"index"`
	CreativeID           string `json:"creative_id"`
	CardURL              string `json:"card_url"`
	State                string `json:"state"`
	Headline             string `json:"headline,omitempty"`
	Caption              string `json:"caption,omitempty"`
	CTA                  string `json:"cta,omitempty"`
	ImagePrompt          string `json:"image_prompt,omitempty"`
	ResourceID           string `json:"resource_id,omitempty"`
	MIME                 string `json:"mime,omitempty"`
	ImageURL             string `json:"image_url,omitempty"`
	BackgroundResourceID string `json:"background_resource_id,omitempty"`
	BackgroundURL        string `json:"background_url,omitempty"`
}

// CampaignView is the resolved structured view of a single campaign and its ordered creatives.
type CampaignView struct {
	AccountID    string                 `json:"account_id,omitempty"`
	BusinessID   string                 `json:"business_id,omitempty"`
	BusinessName string                 `json:"business_name,omitempty"`
	CampaignID   string                 `json:"campaign_id"`
	CampaignURL  string                 `json:"campaign_url"`
	Title        string                 `json:"title,omitempty"`
	Summary      string                 `json:"summary,omitempty"`
	Brief        string                 `json:"brief,omitempty"`
	State        string                 `json:"state"` // ready | generating | failed
	Creatives    []CampaignCreativeView `json:"creatives"`
	Warnings     []string               `json:"warnings,omitempty"`
}

// CanaryReport summarizes schema-drift validation for `pomelli-mcp doctor --deep`.
type CanaryReport struct {
	OK             bool     `json:"ok"`
	BusinessOK     bool     `json:"business_ok"`
	ItemsChecked   bool     `json:"items_checked"`
	BusinessName   string   `json:"business_name,omitempty"`
	CampaignsCount int      `json:"campaigns_count"`
	CreativesCount int      `json:"creatives_count"`
	Warnings       []string `json:"warnings"`
}

// AssetURL constructs Pomelli's canonical authenticated download URL for a resource ID.
func AssetURL(accountID, resourceID string, accountIdx int) string {
	accountID = strings.TrimSpace(accountID)
	resourceID = strings.TrimSpace(resourceID)
	if accountID == "" || resourceID == "" {
		return ""
	}
	if accountIdx < 0 {
		accountIdx = 0
	}
	return fmt.Sprintf("https://labs.google.com/pomelli_downloads/accounts/%s/resources/%s?authuser=%d", accountID, resourceID, accountIdx)
}

func campaignBaseURL(accountIdx int, campaignID string) string {
	if accountIdx > 0 {
		return fmt.Sprintf("https://labs.google.com/u/%d/pomelli/campaigns/%s", accountIdx, campaignID)
	}
	return fmt.Sprintf("https://labs.google.com/pomelli/campaigns/%s", campaignID)
}

// DecodeSnapshot parses a slice of passively captured LabsSageService RPC bodies
// with strict JSPB shape validation. Unexpected shapes record explicit warnings instead
// of silently returning corrupt fields.
func DecodeSnapshot(payloads []RPCPayload) *Snapshot {
	snap := &Snapshot{
		Campaigns: make(map[string]CampaignItem),
		Creatives: make(map[string]CreativeItem),
	}
	for _, p := range payloads {
		if p.Error != "" {
			if p.Method == "GetBusiness" || p.Method == "ListBusinessItems" || p.Method == "GetBusinessItems" {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: capture error: %s", p.Method, p.Error))
			}
			continue
		}
		if p.Status != 0 && (p.Status < 200 || p.Status >= 300) {
			if p.Method == "GetBusiness" || p.Method == "ListBusinessItems" || p.Method == "GetBusinessItems" {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: HTTP %d", p.Method, p.Status))
			}
			continue
		}
		if len(p.Body) == 0 {
			continue
		}
		var root any
		if err := json.Unmarshal(p.Body, &root); err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: invalid JSON: %v", p.Method, err))
			continue
		}
		arr, ok := root.([]any)
		if !ok {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: expected JSPB top-level array", p.Method))
			continue
		}

		switch p.Method {
		case "GetAccount":
			if id, ok := strAt(arr, 0); ok && isPlausibleID(id) {
				snap.AccountID = id
			} else {
				snap.Warnings = append(snap.Warnings, "GetAccount: missing plausible account_id at [0]")
			}

		case "GetBusiness":
			biz, warn := decodeBusinessResponse(arr)
			if warn != "" {
				snap.Warnings = append(snap.Warnings, warn)
				continue
			}
			snap.Business = &biz
			if snap.AccountID == "" && biz.AccountID != "" {
				snap.AccountID = biz.AccountID
			}

		case "ListBusinessItems", "GetBusinessItems":
			rows, ok := arrAt(arr, 0)
			if !ok {
				// Valid empty list responses can be `[]` or `[null]`.
				if len(arr) == 0 || arr[0] == nil {
					snap.ItemsChecked = true
					continue
				}
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: expected item array at [0]", p.Method))
				continue
			}
			snap.ItemsChecked = true
			for idx, rawRow := range rows {
				row, ok := rawRow.([]any)
				if !ok || len(row) < 6 {
					snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s[%d]: expected BusinessItem tuple len>=6", p.Method, idx))
					continue
				}
				itemType, ok := intAt(row, 2)
				if !ok {
					snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s[%d]: non-integer itemType at [2]", p.Method, idx))
					continue
				}
				switch itemType {
				case ItemTypeCampaign:
					camp, warn := decodeCampaignItem(row)
					if warn != "" {
						snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s[%d]: %s", p.Method, idx, warn))
						continue
					}
					snap.Campaigns[camp.CampaignID] = camp
				case ItemTypeCreative:
					cr, warn := decodeCreativeItem(row)
					if warn != "" {
						snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s[%d]: %s", p.Method, idx, warn))
						continue
					}
					snap.Creatives[cr.CreativeID] = cr
				}
			}
		}
	}
	return snap
}

func decodeBusinessResponse(top []any) (Business, string) {
	row, ok := arrAt(top, 0)
	if !ok || len(row) < 6 {
		return Business{}, "GetBusiness: expected nested business tuple at [0] with len>=6"
	}
	bizID, ok1 := strAt(row, 0)
	acctID, ok2 := strAt(row, 1)
	if !ok1 || !isPlausibleID(bizID) || !ok2 || !isPlausibleID(acctID) {
		return Business{}, "GetBusiness: invalid business_id/account_id at [0][0..1]"
	}
	status, _ := intAt(row, 2)
	created, _ := strAt(row, 3)
	updated, _ := strAt(row, 4)

	profile, ok := arrAt(row, 5)
	if !ok || len(profile) < 2 {
		return Business{}, "GetBusiness: missing business profile tuple at [0][5]"
	}
	name, _ := strAt(profile, 0)
	overview, _ := strAt(profile, 1)
	tagline, _ := strAt(profile, 11)
	websiteURL, _ := strAt(profile, 17)

	var fonts []string
	if rawFonts, ok := arrAt(profile, 15); ok {
		for _, f := range rawFonts {
			if s, ok := f.(string); ok && strings.TrimSpace(s) != "" {
				fonts = append(fonts, strings.TrimSpace(s))
			}
		}
	}
	var colors []string
	if rawColors, ok := arrAt(profile, 16); ok {
		for _, entry := range rawColors {
			if tuple, ok := entry.([]any); ok {
				if hex, ok := strAt(tuple, 0); ok && strings.HasPrefix(hex, "#") {
					colors = append(colors, hex)
				}
			}
		}
	}

	return Business{
		BusinessID:    bizID,
		AccountID:     acctID,
		Status:        status,
		CreatedMicros: created,
		UpdatedMicros: updated,
		Name:          name,
		Overview:      overview,
		Tagline:       tagline,
		WebsiteURL:    websiteURL,
		Fonts:         fonts,
		Colors:        colors,
	}, ""
}

func decodeCampaignItem(row []any) (CampaignItem, string) {
	bizID, ok1 := strAt(row, 0)
	campID, ok2 := strAt(row, 1)
	if !ok1 || !isPlausibleID(bizID) || !ok2 || !isPlausibleID(campID) {
		return CampaignItem{}, "campaign missing plausible business_id/campaign_id at [0..1]"
	}
	created, _ := strAt(row, 3)
	updated, _ := strAt(row, 4)

	outer, ok := arrAt(row, 5)
	if !ok {
		return CampaignItem{}, fmt.Sprintf("campaign %s: missing payload array at [5]", campID)
	}
	payload, ok := arrAt(outer, 10)
	if !ok {
		return CampaignItem{}, fmt.Sprintf("campaign %s: missing campaign payload at [5][10]", campID)
	}

	brief, _ := strAt(payload, 0)
	var creativeIDs []string
	if rawIDs, ok := arrAt(payload, 1); ok {
		for _, v := range rawIDs {
			if s, ok := v.(string); ok && isPlausibleID(s) {
				creativeIDs = append(creativeIDs, s)
			}
		}
	}
	var title, summary string
	if pair, ok := arrAt(payload, 19); ok {
		title, _ = strAt(pair, 0)
		summary, _ = strAt(pair, 1)
	}
	var plans []CreativePlan
	if rawPlans, ok := arrAt(payload, 22); ok {
		for _, rawPlan := range rawPlans {
			pt, ok := rawPlan.([]any)
			if !ok {
				continue
			}
			imgPrompt, _ := strAt(pt, 0)
			hl, _ := strAt(pt, 2)
			capText, _ := strAt(pt, 3)
			cta, _ := strAt(pt, 4)
			if hl != "" || capText != "" || imgPrompt != "" {
				plans = append(plans, CreativePlan{
					ImagePrompt: imgPrompt,
					Headline:    hl,
					Caption:     capText,
					CTA:         cta,
				})
			}
		}
	}

	if brief == "" && title == "" && len(creativeIDs) == 0 {
		return CampaignItem{}, fmt.Sprintf("campaign %s: payload [5][10] had no brief, title, or creative IDs (possible JSPB drift)", campID)
	}

	return CampaignItem{
		BusinessID:    bizID,
		CampaignID:    campID,
		CreatedMicros: created,
		UpdatedMicros: updated,
		Title:         title,
		Summary:       summary,
		Brief:         brief,
		CreativeIDs:   creativeIDs,
		Plans:         plans,
	}, ""
}

func decodeCreativeItem(row []any) (CreativeItem, string) {
	bizID, ok1 := strAt(row, 0)
	creativeID, ok2 := strAt(row, 1)
	if !ok1 || !isPlausibleID(bizID) || !ok2 || !isPlausibleID(creativeID) {
		return CreativeItem{}, "creative missing plausible business_id/creative_id at [0..1]"
	}
	created, _ := strAt(row, 3)
	updated, _ := strAt(row, 4)

	payload, ok := arrAt(row, 5)
	if !ok || len(payload) == 0 {
		return CreativeItem{}, fmt.Sprintf("creative %s: missing payload at [5]", creativeID)
	}
	headline, _ := strAt(payload, 0)

	cr := CreativeItem{
		BusinessID:    bizID,
		CreativeID:    creativeID,
		CreatedMicros: created,
		UpdatedMicros: updated,
		Headline:      headline,
		State:         StateGenerating,
	}

	// Versions live in payload[11], nested as [ [ versionTuple, ... ], ... ].
	// Pick the last well-formed version tuple so edits reflect the newest revision.
	var latestVer []any
	if groups, ok := arrAt(payload, 11); ok {
		for _, g := range groups {
			groupArr, ok := g.([]any)
			if !ok {
				continue
			}
			for _, candidate := range groupArr {
				if ver, ok := candidate.([]any); ok && len(ver) >= 3 {
					if vid, ok := strAt(ver, 0); ok && isPlausibleID(vid) {
						latestVer = ver
					}
				}
			}
		}
	}

	if latestVer == nil {
		if headline == "" {
			return CreativeItem{}, fmt.Sprintf("creative %s: missing headline and version tuple (possible JSPB drift)", creativeID)
		}
		return cr, ""
	}

	cr.VersionID, _ = strAt(latestVer, 0)
	cr.StatusEnum, _ = intAt(latestVer, 1)
	cr.Caption, _ = strAt(latestVer, 2)
	cr.ImagePrompt, _ = strAt(latestVer, 3)

	if rs, ok := arrAt(latestVer, 9); ok {
		// Background image + expanded prompt: rs[0][0][2] = [expandedPrompt, [bgResourceID, bgMime]]
		if bgWrap, ok := arrAt(rs, 0); ok {
			if bgInner, ok := arrAt(bgWrap, 0); ok {
				if bgSpec, ok := arrAt(bgInner, 2); ok {
					cr.ExpandedPrompt, _ = strAt(bgSpec, 0)
					if bgAsset, ok := arrAt(bgSpec, 1); ok {
						if bgID, ok := strAt(bgAsset, 0); ok && isPlausibleID(bgID) {
							cr.BackgroundResourceID = bgID
							cr.BackgroundMIME, _ = strAt(bgAsset, 1)
						}
					}
				}
			}
		}
		// Rendered typography/copy fields: rs[2]=headline, rs[3]=description/caption, rs[4]=cta
		if hSpec, ok := arrAt(rs, 2); ok {
			if h, ok := strAt(hSpec, 0); ok && h != "" {
				cr.Headline = h
			}
		}
		if dSpec, ok := arrAt(rs, 3); ok {
			if d, ok := strAt(dSpec, 0); ok && d != "" {
				cr.Caption = d
			}
		}
		if cSpec, ok := arrAt(rs, 4); ok {
			if cta, ok := strAt(cSpec, 0); ok && cta != "" {
				cr.CTA = cta
			}
		}
		// Rendered composite marketing image: rs[7] = [resourceID, mimeType]
		if asset, ok := arrAt(rs, 7); ok {
			if resID, ok := strAt(asset, 0); ok && isPlausibleID(resID) {
				cr.RenderedResourceID = resID
				cr.RenderedMIME, _ = strAt(asset, 1)
			}
		}
	}

	switch {
	case cr.RenderedResourceID != "":
		cr.State = StateReady
	case cr.StatusEnum == 3 || cr.StatusEnum == 4:
		cr.State = StateFailed
	default:
		cr.State = StateGenerating
	}
	return cr, ""
}

// BuildCampaignView resolves a single campaign and its explicitly linked ordered creatives from snap.
func BuildCampaignView(snap *Snapshot, campaignID string, accountIdx int) (CampaignView, bool) {
	if snap == nil {
		return CampaignView{}, false
	}
	camp, hasCamp := snap.Campaigns[campaignID]
	if !hasCamp {
		// If campaignID is empty and exactly one campaign was captured, use it.
		if campaignID == "" && len(snap.Campaigns) == 1 {
			for id, c := range snap.Campaigns {
				campaignID = id
				camp = c
				hasCamp = true
			}
		}
	}
	if !hasCamp {
		return CampaignView{}, false
	}

	acctID := snap.AccountID
	var bizID, bizName string
	if snap.Business != nil {
		bizID = snap.Business.BusinessID
		bizName = snap.Business.Name
		if acctID == "" {
			acctID = snap.Business.AccountID
		}
	}
	if bizID == "" {
		bizID = camp.BusinessID
	}

	orderedIDs := append([]string(nil), camp.CreativeIDs...)

	baseURL := ""
	if campaignID != "" {
		baseURL = campaignBaseURL(accountIdx, campaignID)
	}

	creatives := make([]CampaignCreativeView, 0, len(orderedIDs))
	readyCount := 0
	failedCount := 0

	for idx, cid := range orderedIDs {
		cardURL := ""
		if baseURL != "" {
			cardURL = baseURL + "/" + cid
		}
		cr, found := snap.Creatives[cid]
		if !found {
			// Creative exists in campaign.CreativeIDs but hasn't finished or wasn't fetched yet;
			// hydrate planned headline/caption/CTA from camp.Plans if index matches.
			view := CampaignCreativeView{
				Index:      idx,
				CreativeID: cid,
				CardURL:    cardURL,
				State:      StateGenerating,
			}
			if idx < len(camp.Plans) {
				view.Headline = camp.Plans[idx].Headline
				view.Caption = camp.Plans[idx].Caption
				view.CTA = camp.Plans[idx].CTA
				view.ImagePrompt = camp.Plans[idx].ImagePrompt
			}
			creatives = append(creatives, view)
			continue
		}

		if cr.State == StateReady {
			readyCount++
		} else if cr.State == StateFailed {
			failedCount++
		}
		creatives = append(creatives, CampaignCreativeView{
			Index:                idx,
			CreativeID:           cr.CreativeID,
			CardURL:              cardURL,
			State:                cr.State,
			Headline:             cr.Headline,
			Caption:              cr.Caption,
			CTA:                  cr.CTA,
			ImagePrompt:          cr.ImagePrompt,
			ResourceID:           cr.RenderedResourceID,
			MIME:                 cr.RenderedMIME,
			ImageURL:             AssetURL(acctID, cr.RenderedResourceID, accountIdx),
			BackgroundResourceID: cr.BackgroundResourceID,
			BackgroundURL:        AssetURL(acctID, cr.BackgroundResourceID, accountIdx),
		})
	}

	state := StateGenerating
	switch {
	case len(creatives) > 0 && readyCount == len(creatives):
		state = StateReady
	case failedCount > 0 && readyCount == 0:
		state = StateFailed
	case failedCount > 0 && readyCount+failedCount == len(creatives):
		state = StateFailed
	}

	return CampaignView{
		AccountID:    acctID,
		BusinessID:   bizID,
		BusinessName: bizName,
		CampaignID:   campaignID,
		CampaignURL:  baseURL,
		Title:        camp.Title,
		Summary:      camp.Summary,
		Brief:        camp.Brief,
		State:        state,
		Creatives:    creatives,
		Warnings:     append([]string(nil), snap.Warnings...),
	}, true
}

// ValidateCanary validates decoded passive capture invariants for `doctor --deep`.
func ValidateCanary(snap *Snapshot) CanaryReport {
	rep := CanaryReport{
		Warnings: []string{},
	}
	if snap == nil {
		rep.Warnings = append(rep.Warnings, "no LabsSageService RPC responses captured")
		return rep
	}
	rep.Warnings = append(rep.Warnings, snap.Warnings...)
	if snap.Business != nil && snap.Business.BusinessID != "" && snap.Business.AccountID != "" {
		rep.BusinessOK = true
		rep.BusinessName = snap.Business.Name
	} else {
		rep.Warnings = append(rep.Warnings, "GetBusiness was not captured or failed shape validation")
	}
	rep.ItemsChecked = snap.ItemsChecked
	if !snap.ItemsChecked {
		rep.Warnings = append(rep.Warnings, "no ListBusinessItems or GetBusinessItems response decoded")
	}
	rep.CampaignsCount = len(snap.Campaigns)
	rep.CreativesCount = len(snap.Creatives)

	// Verify decoded campaigns & creatives have expected core fields.
	for id, c := range snap.Campaigns {
		if c.Brief == "" && c.Title == "" {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("campaign %s decoded without brief or title", id))
		}
	}
	for id, cr := range snap.Creatives {
		if cr.Headline == "" && cr.Caption == "" {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("creative %s decoded without headline or caption", id))
		}
	}
	rep.OK = rep.BusinessOK && rep.ItemsChecked && len(rep.Warnings) == 0
	return rep
}

func arrAt(arr []any, idx int) ([]any, bool) {
	if idx < 0 || idx >= len(arr) {
		return nil, false
	}
	v, ok := arr[idx].([]any)
	return v, ok
}

func strAt(arr []any, idx int) (string, bool) {
	if idx < 0 || idx >= len(arr) {
		return "", false
	}
	s, ok := arr[idx].(string)
	return s, ok
}

func intAt(arr []any, idx int) (int, bool) {
	if idx < 0 || idx >= len(arr) {
		return 0, false
	}
	switch n := arr[idx].(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

func isPlausibleID(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 6 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
