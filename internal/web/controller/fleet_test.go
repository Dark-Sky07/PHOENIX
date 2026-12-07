package controller

import (
	"strings"
	"testing"
)

func TestDecodeFleetUpdateCohortInputAcceptsOnlyExplicitEnrollmentIDs(t *testing.T) {
	valid, err := decodeFleetUpdateCohortInput(strings.NewReader(`{"enrollmentIds":[7,11]}`))
	if err != nil || len(valid.EnrollmentIDs) != 2 || valid.EnrollmentIDs[0] != 7 || valid.EnrollmentIDs[1] != 11 {
		t.Fatalf("valid cohort selection = (%+v, %v)", valid, err)
	}
	for _, payload := range []string{
		`{"enrollmentIds":[7],"releaseTag":"v999.0.0-phoenix"}`,
		`{"enrollmentIds":[7],"url":"https://example.invalid/x-ui"}`,
		`{"enrollmentIds":[7]} {}`,
	} {
		if _, err := decodeFleetUpdateCohortInput(strings.NewReader(payload)); err == nil {
			t.Fatalf("cohort input accepted a field or trailing value outside its closed selection contract: %s", payload)
		}
	}
}
