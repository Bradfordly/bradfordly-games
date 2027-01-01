package agent_test

import (
	"net/http"
	"testing"
)

// Every host here stores hunter2, and host.run fails the test when an output has it.
// TestWriteFileRefusesUnsafeFiles and TestWriteFileLogsOverrides do the same for write-file.
func TestNeverLogsAValue(t *testing.T) {
	for _, id := range []string{"hytale", "made-up"} {
		t.Run("success of "+id, func(t *testing.T) {
			newSecretHost(t).run(t, "", "prepare", id).assertSucceeds(t)
		})
	}

	failures := map[string]inputFailure{
		"SSM fails": {id: "hytale", want: "prepare-failed", change: func(_ *testing.T, h *host) {
			h.ssm.intercept = func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				failSSM(w, http.StatusInternalServerError, "InternalServerError")
				return true
			}
		}},
		"SSM's answer is cut off": {id: "hytale", want: "prepare-failed", change: func(_ *testing.T, h *host) {
			h.ssm.intercept = func(w http.ResponseWriter, _ *http.Request, _ int) bool {
				_, err := w.Write([]byte(`{"Parameters":[{"Name":"x","Value":"hunter2-SECRET" hunter2`))
				return err == nil
			}
		}},
		"write-file fails": {id: "hytale", want: writerFailure.want, change: writerFailure.change},
	}
	for name, failure := range inputFailures {
		failures[name] = failure
	}
	for name, failure := range hostFailures {
		failures[name] = inputFailure{id: "hytale", want: failure.want, change: failure.change}
	}
	for name, failure := range worldFailures {
		failures["the world is "+name] = inputFailure{id: "hytale", want: failure.want, change: failure.change}
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			h := newSecretHost(t)
			failure.change(t, h)
			got := h.run(t, "", "prepare", failure.id)
			got.assertFails(t, failure.want)
			if got.stderr == "" {
				t.Error("stderr doesn't say why")
			}
		})
	}
}
