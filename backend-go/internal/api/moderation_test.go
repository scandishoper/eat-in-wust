package api

import (
	"encoding/json"
	"testing"
)

func moderationTestPass() map[string]any {
	return map[string]any{"decision": "PASS", "risk_level": 0, "primary_category": "NONE", "secondary_categories": []string{}, "confidence": 0.99, "reason": "正常评论", "matched_content": []string{}, "requires_human_attention": false}
}

func TestModerationResponseMustSatisfyFullDecisionContract(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"pass", func(map[string]any) {}},
		{"missing-risk", func(v map[string]any) { delete(v, "risk_level") }},
		{"missing-reason", func(v map[string]any) { delete(v, "reason") }},
		{"unknown-field", func(v map[string]any) { v["extra"] = true }},
		{"review-without-human", func(v map[string]any) { v["decision"] = "REVIEW" }},
		{"pass-with-risk-category", func(v map[string]any) { v["primary_category"] = "A10_SPAM" }},
		{"invalid-category", func(v map[string]any) { v["primary_category"] = "UNKNOWN" }},
		{"restrict-without-category", func(v map[string]any) { v["decision"] = "RESTRICT" }},
		{"risk4-without-human", func(v map[string]any) { v["risk_level"] = 4 }},
		{"null-secondary", func(v map[string]any) { v["secondary_categories"] = nil }},
		{"duplicate-secondary", func(v map[string]any) {
			v["decision"] = "REJECT"
			v["primary_category"] = "A10_SPAM"
			v["secondary_categories"] = []string{"A09_PRIVACY", "A09_PRIVACY"}
		}},
		{"risk-none-secondary", func(v map[string]any) {
			v["decision"] = "REJECT"
			v["primary_category"] = "A10_SPAM"
			v["secondary_categories"] = []string{"NONE"}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			v := moderationTestPass()
			test.edit(v)
			data, _ := json.Marshal(v)
			_, err := moderationParse(data)
			if (err == nil) != (test.name == "pass") {
				t.Fatalf("unexpected contract validation: %v", err)
			}
		})
	}
	data, _ := json.Marshal(moderationTestPass())
	if _, err := moderationParse(append(data, []byte(` {}`)...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
}
