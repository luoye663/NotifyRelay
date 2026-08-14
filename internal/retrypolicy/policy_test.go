package retrypolicy

import "testing"

func TestDefaultPolicyIsValid(t *testing.T) {
	policy := Default()
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{408, 425, 429, 500, 599} {
		if !policy.RetriesHTTPStatus(status) {
			t.Fatalf("status %d should retry", status)
		}
	}
	for _, status := range []int{400, 401, 403, 404, 422} {
		if policy.RetriesHTTPStatus(status) {
			t.Fatalf("status %d should not retry", status)
		}
	}
}

func TestPolicyRejectsProtectedAndOverlappingRanges(t *testing.T) {
	for _, ranges := range [][]StatusRange{
		{{From: 400, To: 408}},
		{{From: 500, To: 550}, {From: 550, To: 599}},
	} {
		policy := Default()
		policy.RetryHTTPStatusRanges = ranges
		if err := policy.Validate(); err == nil {
			t.Fatalf("ranges %#v accepted", ranges)
		}
	}
}
