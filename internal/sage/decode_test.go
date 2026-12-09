package sage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixtureCalls(t *testing.T, name string) []RPCPayload {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	var doc struct {
		Calls []struct {
			Method string          `json:"method"`
			Body   json.RawMessage `json:"body"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", name, err)
	}
	out := make([]RPCPayload, 0, len(doc.Calls))
	for _, c := range doc.Calls {
		out = append(out, RPCPayload{Method: c.Method, Body: c.Body})
	}
	return out
}

func TestDecodeSettledCampaignFixture(t *testing.T) {
	calls := loadFixtureCalls(t, "campaign_settled.json")
	snap := DecodeSnapshot(calls)

	if len(snap.Warnings) != 0 {
		t.Fatalf("expected 0 warnings on settled fixture, got: %v", snap.Warnings)
	}
	if snap.AccountID != "8eGecYK2ak2678M0_MO46T" {
		t.Fatalf("unexpected account_id: %q", snap.AccountID)
	}
	if snap.Business == nil || snap.Business.Name != "example-app.test" {
		t.Fatalf("unexpected business: %+v", snap.Business)
	}
	if len(snap.Business.Fonts) == 0 || snap.Business.Fonts[0] != "Manrope" {
		t.Fatalf("expected Manrope font, got %v", snap.Business.Fonts)
	}
	if len(snap.Business.Colors) < 2 || snap.Business.Colors[0] != "#2563eb" {
		t.Fatalf("expected brand colors, got %v", snap.Business.Colors)
	}

	view, ok := BuildCampaignView(snap, "aSJXbgrgYp8fxhxdrz4_2f", 0)
	if !ok {
		t.Fatalf("expected BuildCampaignView to succeed")
	}
	if view.State != StateReady {
		t.Fatalf("expected state=%s, got %s", StateReady, view.State)
	}
	if view.Title != "Managed Hocuspocus Backend Without Lock-In" {
		t.Fatalf("unexpected title: %q", view.Title)
	}
	if !strings.Contains(view.Brief, "Hocuspocus") {
		t.Fatalf("unexpected brief: %q", view.Brief)
	}
	if len(view.Creatives) != 4 {
		t.Fatalf("expected 4 ordered creatives, got %d", len(view.Creatives))
	}

	// Verify exact ordering and resource-ID -> download URL mapping observed in live DOM.
	wantResources := []string{
		"8B1QZug2Xop4zyjBdWC_v5",
		"8L9VvPAkvv7dLIFgZnwkQ5",
		"8v-E32VVSsbdWVszTI7_Wp",
		"96MZbMDJcpT0ozgHvii_KY",
	}
	for i, cr := range view.Creatives {
		if cr.State != StateReady {
			t.Errorf("creative[%d] state = %s, want ready", i, cr.State)
		}
		if cr.ResourceID != wantResources[i] {
			t.Errorf("creative[%d] resource_id = %q, want %q", i, cr.ResourceID, wantResources[i])
		}
		wantURL := "https://labs.google.com/pomelli_downloads/accounts/8eGecYK2ak2678M0_MO46T/resources/" + wantResources[i] + "?authuser=0"
		if cr.ImageURL != wantURL {
			t.Errorf("creative[%d] image_url = %q, want %q", i, cr.ImageURL, wantURL)
		}
		if cr.Headline == "" || cr.Caption == "" || cr.CTA == "" {
			t.Errorf("creative[%d] missing copy: headline=%q caption=%q cta=%q", i, cr.Headline, cr.Caption, cr.CTA)
		}
		if !strings.HasSuffix(cr.CardURL, "/"+cr.CreativeID) {
			t.Errorf("creative[%d] bad card_url: %q", i, cr.CardURL)
		}
	}

	canary := ValidateCanary(snap)
	if !canary.OK || !canary.BusinessOK || canary.CampaignsCount < 1 || canary.CreativesCount != 4 {
		t.Fatalf("expected healthy canary report, got %+v", canary)
	}
}

func TestDecodeInFlightAndFailedCampaignStates(t *testing.T) {
	// Campaign with 2 creatives: one ready, one still generating (no rendered resource yet).
	inFlightCalls := []RPCPayload{
		{
			Method: "GetBusiness",
			Body:   json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview",null,null,null,null,null,null,null,null,null,"Tagline"]]]`),
		},
		{
			Method: "GetBusinessItems",
			Body: json.RawMessage(`[[
				["biz_123456","camp_123456",2,"1","2",[null,null,null,null,null,null,null,null,null,null,[
					"Launch brief",
					["cr_ready01","cr_pend02"],
					null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,null,
					["Launch Title","Launch Summary"],
					null,null,
					[
						["prompt 1",[],"Headline 1","Caption 1","Try now"],
						["prompt 2",[],"Headline 2","Caption 2","Learn more"]
					]
				]]],
				["biz_123456","cr_ready01",4,"1","2",["Headline 1",null,null,null,null,null,null,null,null,null,null,[[[
					"ver_123456",2,"Caption 1","prompt 1","1","2","3",null,null,
					[null,null,["Headline 1"], ["Caption 1"], ["Try now"], null, null, ["res_ready1","image/png"]]
				]]]]]
			]]`),
		},
	}

	snap := DecodeSnapshot(inFlightCalls)
	view, ok := BuildCampaignView(snap, "camp_123456", 1)
	if !ok {
		t.Fatalf("expected campaign view")
	}
	if view.State != StateGenerating {
		t.Fatalf("expected generating state while creative 2 is pending, got %q", view.State)
	}
	if len(view.Creatives) != 2 {
		t.Fatalf("expected 2 creatives, got %d", len(view.Creatives))
	}
	if view.Creatives[0].State != StateReady || !strings.Contains(view.Creatives[0].ImageURL, "authuser=1") {
		t.Errorf("unexpected creative[0]: %+v", view.Creatives[0])
	}
	if view.Creatives[1].State != StateGenerating || view.Creatives[1].Headline != "Headline 2" || view.Creatives[1].Caption != "Caption 2" {
		t.Errorf("expected pending creative[1] hydrated from plan, got %+v", view.Creatives[1])
	}

	// Failed creative (statusEnum=3, no rendered resource).
	failedCalls := []RPCPayload{
		inFlightCalls[0],
		{
			Method: "GetBusinessItems",
			Body: json.RawMessage(`[[
				["biz_123456","camp_fail01",2,"1","2",[null,null,null,null,null,null,null,null,null,null,["Brief",["cr_fail01"]]]],
				["biz_123456","cr_fail01",4,"1","2",["Failed Card",null,null,null,null,null,null,null,null,null,null,[[[
					"ver_fail01",3,"Caption","prompt","1","2","3",null,null,[null,null,["Failed Card"]]
				]]]]]
			]]`),
		},
	}
	failSnap := DecodeSnapshot(failedCalls)
	failView, ok := BuildCampaignView(failSnap, "camp_fail01", 0)
	if !ok || failView.State != StateFailed {
		t.Fatalf("expected failed campaign view, got ok=%v view=%+v", ok, failView)
	}
}

func TestDecodeDetectsJSPBShapeDrift(t *testing.T) {
	// Shifted indices: GetBusiness puts a number at [0][0] and campaign omits payload at [5][10].
	drifted := []RPCPayload{
		{Method: "GetBusiness", Body: json.RawMessage(`[[123, "acct_123456", 6, "1", "2", ["Name"]]]`)},
		{Method: "GetBusinessItems", Body: json.RawMessage(`[[["biz_123456","camp_123456",2,"1","2",["shifted"]]]]`)},
	}
	snap := DecodeSnapshot(drifted)
	if len(snap.Warnings) < 2 {
		t.Fatalf("expected drift warnings for shifted JSPB indices, got: %v", snap.Warnings)
	}
	canary := ValidateCanary(snap)
	if canary.OK {
		t.Fatalf("expected canary to fail on drifted JSPB payload: %+v", canary)
	}
}

func TestBuildCampaignViewDoesNotLeakUnlinkedCreatives(t *testing.T) {
	calls := []RPCPayload{
		{
			Method: "GetBusiness",
			Body:   json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`),
		},
		{
			Method: "GetBusinessItems",
			Body: json.RawMessage(`[[
				["biz_123456","camp_empty1",2,"1","2",[null,null,null,null,null,null,null,null,null,null,["Empty brief",[]]]],
				["biz_123456","cr_other01",4,"1","2",["Other Campaign Card",null,null,null,null,null,null,null,null,null,null,[[[
					"ver_other1",2,"Other Caption","prompt","1","2","3",null,null,
					[null,null,["Other Campaign Card"],["Other Caption"],["Buy"],null,null,["res_other1","image/png"]]
				]]]]]
			]]`),
		},
	}
	snap := DecodeSnapshot(calls)

	// Missing requested campaign must return ok=false rather than grabbing cr_other01.
	if _, ok := BuildCampaignView(snap, "camp_missing", 0); ok {
		t.Fatalf("expected BuildCampaignView to fail when requested campaign is absent")
	}
	// Campaign with empty CreativeIDs must return 0 creatives rather than leaking cr_other01.
	view, ok := BuildCampaignView(snap, "camp_empty1", 0)
	if !ok {
		t.Fatalf("expected camp_empty1 view to build")
	}
	if len(view.Creatives) != 0 {
		t.Fatalf("expected 0 creatives for camp_empty1 (no cross-campaign leak), got %+v", view.Creatives)
	}
}

func TestValidateCanaryRequiresItemsResponse(t *testing.T) {
	bizOnly := DecodeSnapshot([]RPCPayload{
		{Method: "GetBusiness", Body: json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`)},
	})
	if rep := ValidateCanary(bizOnly); rep.OK || rep.ItemsChecked {
		t.Fatalf("expected canary to fail when no item RPC decoded: %+v", rep)
	}

	// Valid empty list response satisfies ItemsChecked.
	emptyItems := DecodeSnapshot([]RPCPayload{
		{Method: "GetBusiness", Body: json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`)},
		{Method: "ListBusinessItems", Body: json.RawMessage(`[[]]`)},
	})
	if rep := ValidateCanary(emptyItems); !rep.OK || !rep.ItemsChecked {
		t.Fatalf("expected valid empty ListBusinessItems to pass canary: %+v", rep)
	}

	// Failed item capture must fail canary.
	erroredItems := DecodeSnapshot([]RPCPayload{
		{Method: "GetBusiness", Body: json.RawMessage(`[["biz_123456","acct_123456",6,"1","2",["Acme","Overview"]]]`)},
		{Method: "ListBusinessItems", Error: "network timeout"},
	})
	if rep := ValidateCanary(erroredItems); rep.OK {
		t.Fatalf("expected errored item capture to fail canary: %+v", rep)
	}
}
