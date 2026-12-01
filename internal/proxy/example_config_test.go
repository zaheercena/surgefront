package proxy

import (
	"os"
	"testing"

	"github.com/zaheercena/surgefront/internal/config"
)

func TestExampleShopConfigParses(t *testing.T) {
	raw, err := os.ReadFile("../../examples/proxy/shop.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(raw, config.EnvProduction, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.domain("shop.example.com"); !ok {
		t.Fatal("shop.example.com was not loaded")
	}
	if cfg.Policies["checkout"].Action != actionQueue || cfg.Policies["public"].Action != actionBypass {
		t.Fatalf("policies = %+v", cfg.Policies)
	}
}
