package baseline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// scriptedQuerier answers each QueryRow in order. A reply either fails the scan
// or assigns its values to the scan destinations; running out of replies means
// the code under test reached a check the scenario said it should never reach.
type scriptedQuerier struct {
	t       *testing.T
	replies []reply
	calls   int
}
type reply struct {
	vals []any
	err  error
}
type scriptedRow struct {
	t *testing.T
	r reply
}

func (q *scriptedQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	q.t.Helper()
	if q.calls >= len(q.replies) {
		q.t.Fatalf("unexpected query %d: admission continued past the failing step", q.calls+1)
	}
	q.calls++
	return scriptedRow{q.t, q.replies[q.calls-1]}
}
func (r scriptedRow) Scan(dest ...any) error {
	if r.r.err != nil {
		return r.r.err
	}
	if len(dest) != len(r.r.vals) {
		r.t.Fatalf("scan wants %d values, scripted %d", len(dest), len(r.r.vals))
	}
	for i, v := range r.r.vals {
		switch d := dest[i].(type) {
		case *bool:
			*d = v.(bool)
		case *int:
			*d = v.(int)
		case *string:
			*d = v.(string)
		default:
			r.t.Fatalf("unsupported scan destination %T", dest[i])
		}
	}
	return nil
}

func ok(v ...any) reply    { return reply{vals: v} }
func fail(err error) reply { return reply{err: err} }

// A syntactically perfect pgx server error: its text carries a host and login,
// which must never reach the admission error.
var leakyServerError = &pgconn.PgError{Severity: "FATAL", Code: "57P01", Message: `terminating connection for user "aggro_render_backup_login" at host db.internal`}

func identityOK() reply { return ok(180000, Identity, checksum()) }

// scenario is the admission sequence up to and including the check that fails:
// identity, receipts, [console absent], receipt ACL, [session fn], recovery fn,
// login capability. Each prefix check passes.
type scenario struct {
	name string
	step string
	msg  string
	// replies up to and including the failing one, with failing(reply) last.
	prefix func() []reply
}

func admissionScenarios() []scenario {
	return []scenario{
		{"identity", StepIdentity, "fresh database identity unavailable", func() []reply { return nil }},
		{"forward-receipts", StepForwardReceipts, "required forward upgrade receipt unavailable or differs", func() []reply { return []reply{identityOK()} }},
		{"console-absent", StepConsoleAbsent, "console schemas or roles remain after retirement", func() []reply {
			return []reply{identityOK(), ok(true, true, false)}
		}},
		{"receipt-acl", StepReceiptACL, "forward upgrade receipt capability differs", func() []reply {
			return []reply{identityOK(), ok(true, false, false)}
		}},
		{"session-admit-fn", StepSessionAdmitFn, "provider session admission function differs from reviewed artifact", func() []reply {
			return []reply{identityOK(), ok(true, false, true), ok(true)}
		}},
		{"recovery-fn", StepRecoveryFn, "provider recovery function differs from reviewed artifact", func() []reply {
			return []reply{identityOK(), ok(true, false, false), ok(true)}
		}},
		{"login-capability", StepLoginCapability, "database login exceeds or differs from workload capability", func() []reply {
			return []reply{identityOK(), ok(true, false, false), ok(true), ok(true)}
		}},
	}
}

// failingReply is the reply for the scenario's own check: a refusal (false), a
// query error, or a deadline.
func failingReply(s scenario, kind string) reply {
	switch kind {
	case "query error":
		return fail(leakyServerError)
	case "deadline":
		return fail(fmt.Errorf("query: %w", context.DeadlineExceeded))
	}
	switch s.name {
	case "identity":
		return ok(180000, "other-identity", "sum") // a baseline from a different build
	case "forward-receipts":
		return ok(false, false, false)
	}
	return ok(false)
}

func TestVerifyNamesTheRefusingStep(t *testing.T) {
	for _, s := range admissionScenarios() {
		for _, kind := range []string{"refusal", "query error"} {
			t.Run(s.name+"/"+kind, func(t *testing.T) {
				q := &scriptedQuerier{t: t, replies: append(s.prefix(), failingReply(s, kind))}
				err := Verify(context.Background(), q, "aggro_render_backup")
				var step *StepError
				if !errors.As(err, &step) || step.Step != s.step {
					t.Fatalf("got %v, want step %q", err, s.step)
				}
				want := s.msg
				if s.name == "identity" && kind == "refusal" {
					want = "database version or baseline identity differs"
				}
				if err.Error() != want {
					t.Fatalf("static message changed: %q", err.Error())
				}
				if q.calls != len(q.replies) {
					t.Fatalf("admission stopped after %d of %d checks", q.calls, len(q.replies))
				}
				for _, secret := range []string{"aggro_render_backup_login", "db.internal", "57P01"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error carries driver text: %q", err)
					}
				}
			})
		}
	}
}

// A check that ran out of time says nothing about what the database holds, so it
// reports the deadline, not the check it was running.
func TestVerifyReportsADeadlineAsTimeout(t *testing.T) {
	for _, s := range admissionScenarios() {
		t.Run(s.name, func(t *testing.T) {
			q := &scriptedQuerier{t: t, replies: append(s.prefix(), failingReply(s, "deadline"))}
			err := Verify(context.Background(), q, "aggro_render_backup")
			var step *StepError
			if !errors.As(err, &step) || step.Step != StepTimeout {
				t.Fatalf("got %v, want step %q", err, StepTimeout)
			}
			if err.Error() != s.msg {
				t.Fatalf("static message changed: %q", err.Error())
			}
		})
	}
}

func TestVerifyIdentityMismatchedVersionNamesIdentity(t *testing.T) {
	for _, v := range []int{170000, 190000} {
		q := &scriptedQuerier{t: t, replies: []reply{ok(v, Identity, checksum())}}
		var step *StepError
		if err := VerifyIdentity(context.Background(), q); !errors.As(err, &step) || step.Step != StepIdentity {
			t.Fatal(v, err)
		}
	}
}

func TestVerifyUnknownGroupNamesLoginCapabilityBeforeAnyQuery(t *testing.T) {
	q := &scriptedQuerier{t: t}
	var step *StepError
	if err := Verify(context.Background(), q, "aggro_render_console"); !errors.As(err, &step) || step.Step != StepLoginCapability || q.calls != 0 {
		t.Fatal(err, q.calls)
	}
}

func TestVerifyAcceptsEveryCheckPassing(t *testing.T) {
	q := &scriptedQuerier{t: t, replies: []reply{identityOK(), ok(true, false, false), ok(true), ok(true), ok(true)}}
	if err := Verify(context.Background(), q, "aggro_render_backup"); err != nil {
		t.Fatal(err)
	}
}

// The step vocabulary is part of the log contract: steps are short static words.
func TestAdmissionStepVocabularyIsFixed(t *testing.T) {
	got := []string{StepIdentity, StepForwardReceipts, StepReceiptACL, StepConsoleAbsent, StepSessionAdmitFn, StepRecoveryFn, StepLoginCapability, StepTimeout}
	want := []string{"identity", "forward-receipts", "receipt-acl", "console-absent", "session-admit-fn", "recovery-fn", "login-capability", "timeout"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal(got)
	}
}
