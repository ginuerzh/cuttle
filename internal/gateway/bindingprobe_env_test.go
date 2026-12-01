package gateway

import (
	"strings"
	"testing"
)

func TestBindingProbeEnvExcludesSecrets(t *testing.T) {
	t.Setenv("CUTTLE_ADMIN_PASSWORD", "super-secret-password")
	t.Setenv("OPENAI_API_KEY", "sk-secret-key")

	p := &bindingProbe{
		entrypointID:   "e_1",
		entrypointName: "default",
		routeID:        "r_1",
		routeName:      "primary",
		index:          2,
	}
	env := p.probeEnv()
	joined := strings.Join(env, "\n")

	for _, forbidden := range []string{"CUTTLE_ADMIN_PASSWORD=", "OPENAI_API_KEY="} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("probeEnv leaked secret variable %s", forbidden)
		}
	}
	for _, want := range []string{
		"CUTTLE_ENTRYPOINT_ID=e_1",
		"CUTTLE_ENTRYPOINT_NAME=default",
		"CUTTLE_ROUTE_ID=r_1",
		"CUTTLE_ROUTE_NAME=primary",
		"CUTTLE_BINDING_INDEX=2",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("probeEnv missing %s", want)
		}
	}
}
