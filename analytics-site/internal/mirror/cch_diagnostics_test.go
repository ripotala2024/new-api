package mirror

import "testing"

func TestClassifyCCHFake200ScreenshotCase(t *testing.T) {
	status := 502
	diagnostics, attempts, err := ClassifyCCHFake200(
		"Provider returned: FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY",
		\`[{"statusCode":502,"statusCodeInferred":false,"errorMessage":"JSON 中 error.message 非空","reason":"retry_failed"}]\`,
		&status,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !diagnostics.Detected || diagnostics.Code != "FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY" {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	if diagnostics.Evidence != "explicit_fake200_marker" || !diagnostics.Terminal || diagnostics.Fallback {
		t.Fatalf("unexpected outcome: %+v", diagnostics)
	}
	if len(attempts) != 1 || attempts[0].AttemptIndex != 0 || !attempts[0].IsFinalAttempt {
		t.Fatalf("unexpected attempts: %+v", attempts)
	}
}

func TestClassifyCCHFake200FallbackSuccess(t *testing.T) {
	status := 200
	diagnostics, attempts, err := ClassifyCCHFake200(
		"",
		\`[
			{"statusCode":502,"statusCodeInferred":false,"errorMessage":"FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY","reason":"retry_failed"},
			{"statusCode":200,"statusCodeInferred":false,"errorMessage":"","reason":"success"}
		]\`,
		&status,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !diagnostics.Detected || !diagnostics.Fallback || diagnostics.Terminal {
		t.Fatalf("unexpected outcome: %+v", diagnostics)
	}
	if len(attempts) != 2 || !attempts[1].IsFinalAttempt || attempts[0].IsFinalAttempt {
		t.Fatalf("unexpected attempts: %+v", attempts)
	}
}

func TestClassifyCCHFake200InferredOnly(t *testing.T) {
	status := 429
	diagnostics, _, err := ClassifyCCHFake200(
		"rate limited",
		\`[{"statusCode":429,"statusCodeInferred":true,"errorMessage":"rate limited"}]\`,
		&status,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !diagnostics.Detected || diagnostics.Evidence != "status_inferred_only" || !diagnostics.StatusInferred {
		t.Fatalf("unexpected inferred diagnostics: %+v", diagnostics)
	}
}

func TestClassifyCCHFake200RejectsInvalidChain(t *testing.T) {
	_, _, err := ClassifyCCHFake200("", "{broken", nil)
	if err == nil {
		t.Fatal("expected invalid provider_chain error")
	}
}
