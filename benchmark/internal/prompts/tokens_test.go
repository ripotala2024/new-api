package prompts

import "testing"

func TestEstimateTokens_Stable(t *testing.T) {
	a := EstimateTokens("hello world, this is a benchmark prompt")
	if a < 5 || a > 50 {
		t.Errorf("token count out of expected range: %d", a)
	}
}

func TestEstimateTokens_LongerInputHasMore(t *testing.T) {
	short := EstimateTokens("hello")
	long := EstimateTokens(`Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua.`)
	if long <= short {
		t.Fatalf("long(%d) should > short(%d)", long, short)
	}
}
