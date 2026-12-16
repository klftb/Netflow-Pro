package repository

import "testing"

func TestValidateIPOrCIDR(t *testing.T) {
	validCases := []struct {
		raw       string
		allowCIDR bool
		wantNorm  string
		wantCIDR  bool
	}{
		{" 192.0.2.10 ", false, "192.0.2.10", false},
		{"192.0.2.0/24", true, "192.0.2.0/24", true},
		{"2001:db8::1", false, "2001:db8::1", false},
		{"", true, "", false},
	}

	for _, tc := range validCases {
		norm, isCIDR, err := ValidateIPOrCIDR(tc.raw, tc.allowCIDR)
		if err != nil {
			t.Errorf("ValidateIPOrCIDR(%q, %v) unexpected error: %v", tc.raw, tc.allowCIDR, err)
			continue
		}
		if norm != tc.wantNorm || isCIDR != tc.wantCIDR {
			t.Errorf("ValidateIPOrCIDR(%q, %v) = (%q, %v), want (%q, %v)", tc.raw, tc.allowCIDR, norm, isCIDR, tc.wantNorm, tc.wantCIDR)
		}
	}

	invalidPayloads := []struct {
		raw       string
		allowCIDR bool
	}{
		{"1.1.1.1\\' OR 1=1--", true},
		{"1.1.1.1'; DROP TABLE ntopng.flows_raw;--", true},
		{"192.0.2.1 OR 1=1", true},
		{"192.0.2.0/99", true},
		{"192.0.2.0/24", false},
		{"not-an-ip", false},
	}

	for _, tc := range invalidPayloads {
		if _, _, err := ValidateIPOrCIDR(tc.raw, tc.allowCIDR); err == nil {
			t.Errorf("expected error for invalid/SQLi input %q (allowCIDR=%v), got nil", tc.raw, tc.allowCIDR)
		}
	}
}

func TestAppendDirectionalFlowIPFilters(t *testing.T) {
	var conds []string
	var args []interface{}
	err := appendDirectionalFlowIPFilters("192.0.2.1", "198.51.100.0/24", "203.0.113.5", "all", &conds, &args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(conds) != 2 {
		t.Fatalf("expected 2 filter clauses, got %d: %v", len(conds), conds)
	}
	if len(args) != 5 {
		t.Fatalf("expected 5 positional ? args (exporter + 4 directional src/dst), got %d: %v", len(args), args)
	}

	// Malicious injection attempt must fail immediately before building SQL
	var badConds []string
	var badArgs []interface{}
	if err := appendDirectionalFlowIPFilters("192.0.2.1\\'", "", "", "all", &badConds, &badArgs); err == nil {
		t.Fatal("expected SQL injection exporter_ip payload to be rejected")
	}
}
