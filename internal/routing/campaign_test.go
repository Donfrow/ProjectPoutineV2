package routing

import (
	"strings"
	"testing"
)

func TestCampaignInputScope(t *testing.T) {
	for _, tag := range []string{"", "Bad Tag", "north south", "root!", strings.Repeat("a", 41)} {
		if campaignTag.MatchString(tag) {
			t.Fatal(tag)
		}
	}
	for _, tag := range []string{"support", "en-1", "customer_2"} {
		if !campaignTag.MatchString(tag) {
			t.Fatal(tag)
		}
	}
	var scope CampaignList
	scope.Tags = []string{"support", "main"}
	if !scope.allows("support") || scope.allows("other") {
		t.Fatal("scope")
	}
	if campaignSource("A") == campaignSource("a") || len(campaignSource(strings.Repeat("a", 120))) > 120 {
		t.Fatal("source collision or overflow")
	}
}
