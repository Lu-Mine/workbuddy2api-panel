package pool

import (
	"testing"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
)

func TestAccountDailyCreditLimitCoolAndRecoverOnEarn(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "g1", Domain: "www.workbuddy.ai", AccessToken: "tok"})
	p.Add(&auth.Auth{UID: "c1", Domain: "www.workbuddy.cn", AccessToken: "tok"})
	p.SetCredits("g1", 350, 350)
	p.SetCredits("c1", 1000, 1000)
	p.SetAccountDailyCreditLimits(0, map[string]float64{"global": 29, "cn": 0}, nil)

	// 0-credit request never triggers cap.
	p.NoteModelCost("g1", "deepseek-v4.1-flash", 0, 10000)
	if got := p.PickExcludingForRealm(nil, "deepseek-v4.1-flash", "global"); got == nil || got.UID != "g1" {
		t.Fatalf("expected g1 pickable after 0-credit usage, got %v", got)
	}

	// Paid usage reaching 29 cools down g1.
	p.NoteModelCost("g1", "glm-5.4", 29.0, 1000)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got != nil {
		t.Fatalf("expected g1 cooled after hitting 29 limit, got %v", got.UID)
	}

	// CN has 0 (unlimited), so 50 credits does not block c1.
	p.NoteModelCost("c1", "glm-5.4", 50.0, 1000)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "cn"); got == nil || got.UID != "c1" {
		t.Fatalf("expected c1 unlimited, got %v", got)
	}

	// Earning credits clears cooldown and resets daily spend.
	p.SetCredits("g1", 380, 380)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got == nil || got.UID != "g1" {
		t.Fatalf("expected g1 recovered after earning credits, got %v", got)
	}
}

func TestAccountDailyCreditLimitDisabledUnblocksAndNoPickReportsCreditCap(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "g1", Domain: "www.workbuddy.ai", AccessToken: "tok"})
	p.SetCredits("g1", 500, 500)
	p.SetAccountDailyCreditLimits(0, map[string]float64{"global": 29}, nil)

	p.NoteModelCost("g1", "glm-5.4", 30.0, 1000)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got != nil {
		t.Fatalf("expected g1 blocked after hitting limit, got %v", got)
	}

	// NoPickForRealm must classify credit-cap blocks instead of reporting healthy=1.
	np := p.NoPickForRealm("glm-5.4", "global", nil)
	if np.CreditCap != 1 || np.Healthy != 0 {
		t.Fatalf("expected CreditCap=1 Healthy=0, got %+v", np)
	}

	// Disabling the limit (setting to 0) must unblock accounts with stale creditCapBlocked.
	p.SetAccountDailyCreditLimits(0, map[string]float64{"global": 0}, nil)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got == nil || got.UID != "g1" {
		t.Fatalf("expected g1 unblocked after limit disabled, got %v", got)
	}
}

func TestAccountDailyCreditLimitRecoversViaSchedulerRefreshOrder(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "g1", Domain: "www.workbuddy.ai", AccessToken: "tok"})
	p.SetCredits("g1", 500, 500)
	p.SetAccountDailyCreditLimits(0, map[string]float64{"global": 29}, nil)

	p.NoteModelCost("g1", "glm-5.4", 30.0, 1000)
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got != nil {
		t.Fatalf("expected g1 blocked after hitting limit, got %v", got)
	}

	// Production scheduler calls ReenableIfCredits BEFORE SetCreditsSnapshot.
	p.ReenableIfCredits("g1", 530, 530)
	p.SetCreditsSnapshot("g1", CreditsSnapshot{Remain: 530, Total: 530})
	if got := p.PickExcludingForRealm(nil, "glm-5.4", "global"); got == nil || got.UID != "g1" {
		t.Fatalf("expected g1 unblocked when ReenableIfCredits observes earned credits, got %v", got)
	}
}

func TestGlobalRuleRecomputedWhenAuthAttachedAfterStateLoad(t *testing.T) {
	dir := t.TempDir()
	stateFile := dir + "/state.json"

	p1 := New(stateFile)
	p1.Add(&auth.Auth{UID: "g1", Domain: "www.workbuddy.ai", AccessToken: "tok"})
	r, err := p1.UpsertRule(ModelRule{
		Name:   "global allow",
		Mode:   RuleModeAllow,
		Models: []string{"global:deepseek-v4.1-flash"},
	})
	if err != nil {
		t.Fatalf("UpsertRule: %v", err)
	}
	if _, err := p1.AssignRules("g1", []string{r.ID}); err != nil {
		t.Fatalf("AssignRules: %v", err)
	}
	p1.Flush()

	// Reload from state.json, then attach real global auth (simulating startup).
	p2 := New(stateFile)
	p2.Add(&auth.Auth{UID: "g1", Domain: "www.workbuddy.ai", AccessToken: "tok"})
	if !p2.RuleBlocked("g1", "global:deepseek-v4.1-flash-sg") {
		t.Fatalf("expected global allow rule to block unlisted model after reload")
	}
	if p2.RuleBlocked("g1", "global:deepseek-v4.1-flash") {
		t.Fatalf("expected global allow rule to allow listed model after reload")
	}
}
