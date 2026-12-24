package config

import (
	"strings"
	"testing"
)

func TestEffectiveSafeguardsMode(t *testing.T) {
	g := Gateway{}
	if got := g.EffectiveSafeguardsMode(""); got != SafeguardsModePassthrough {
		t.Fatalf("empty default = %q, want %q", got, SafeguardsModePassthrough)
	}
	if got := g.EffectiveSafeguardsMode("Passthrough"); got != SafeguardsModePassthrough {
		t.Fatalf("route override = %q, want %q", got, SafeguardsModePassthrough)
	}
	g.Safeguards.Mode = "classifier"
	if got := g.EffectiveSafeguardsMode(""); got != SafeguardsModeClassifier {
		t.Fatalf("gateway default = %q, want %q", got, SafeguardsModeClassifier)
	}
	if got := g.EffectiveSafeguardsMode("strip"); got != SafeguardsModeStrip {
		t.Fatalf("route override strip = %q, want %q", got, SafeguardsModeStrip)
	}
}

func TestValidateSafeguardsConfig(t *testing.T) {
	nodeIDs := map[string]bool{"node_1": true}
	nodeIDByName := map[string]string{"default": "node_1"}

	if err := validateSafeguardsConfig(Safeguards{Mode: "strip"}, nodeIDs, nodeIDByName); err != nil {
		t.Fatalf("strip should be valid: %v", err)
	}
	if err := validateSafeguardsConfig(Safeguards{Mode: "passthrough"}, nodeIDs, nodeIDByName); err != nil {
		t.Fatalf("passthrough should be valid: %v", err)
	}
	if err := validateSafeguardsConfig(Safeguards{Mode: "classifier", ClassifierNode: "node_1"}, nodeIDs, nodeIDByName); err != nil {
		t.Fatalf("classifier with valid node should be valid: %v", err)
	}

	if err := validateSafeguardsConfig(Safeguards{Mode: "classifier"}, nodeIDs, nodeIDByName); err == nil {
		t.Fatal("classifier without classifierNode should fail")
	}
	if err := validateSafeguardsConfig(Safeguards{Mode: "classifier", ClassifierNode: "missing"}, nodeIDs, nodeIDByName); err == nil {
		t.Fatal("classifier with unknown node should fail")
	}
	if err := validateSafeguardsConfig(Safeguards{Mode: "invalid"}, nodeIDs, nodeIDByName); err == nil || !strings.Contains(err.Error(), "strip, passthrough or classifier") {
		t.Fatalf("expected invalid mode error, got %v", err)
	}
	if err := validateSafeguardsConfig(Safeguards{TranscriptCharBudget: -1}, nodeIDs, nodeIDByName); err == nil {
		t.Fatal("negative transcriptCharBudget should fail")
	}
}

func TestSafeguardPolicyValidation(t *testing.T) {
	var cfg Config
	cfg.applyDefaults()
	if cfg.Gateway.Safeguards.Mode != SafeguardsModePassthrough {
		t.Fatal("native review must be preserved by default")
	}
	cfg.Gateway.Safeguards.AllowedGatewayKeys = []string{"gk_0000000001"}
	if err := Validate(&cfg); err == nil || !strings.Contains(err.Error(), "allowedGatewayKeys") {
		t.Fatalf("unexpected key validation: %v", err)
	}
	if err := validateSafeguardsConfig(Safeguards{RequestsPerMinute: -1}, nil, nil); err == nil {
		t.Fatal("negative quota accepted")
	}
}
