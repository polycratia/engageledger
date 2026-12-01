package nte

import (
	"errors"
	"strings"
	"testing"

	"github.com/polycratia/engageledger/journal"
)

func TestEntryBodyRefusesWhatItWillNotLog(t *testing.T) {
	n := newLedger(t, 40*hour).fold()
	body, err := n.EntryBody("2026-04-06", 8*hour)
	if err != nil {
		t.Fatalf("EntryBody: %v", err)
	}
	if len(body) != 2 || body["date"] != "2026-04-06" || body["minutes"] != 8*hour {
		t.Errorf("body = %#v, want the date and the minutes alone", body)
	}

	cases := []struct {
		name    string
		date    string
		minutes int64
		want    string
	}{
		{"a loose date", "2026-4-6", hour, "YYYY-MM-DD"},
		{"a date that is an instant", "2026-04-06T09:00:00Z", hour, "YYYY-MM-DD"},
		{"an entry of no minutes", "2026-04-06", 0, "logs nothing"},
		{"an entry of negative minutes", "2026-04-06", -hour, "logs nothing"},
		{"an entry of one minute past the cap", "2026-04-06", 40*hour + 1, "2400 minutes remain"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := n.EntryBody(c.date, c.minutes)
			if err == nil {
				t.Fatalf("EntryBody returned %#v, want an error", got)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q should mention %q", err, c.want)
			}
		})
	}
}

func TestAHeadThatNamesNoCapReachesNoThreshold(t *testing.T) {
	h := head(0)
	delete(h, "nte_cap_minutes")
	l := openedLedger(t, h)
	got := l.fold()
	if got.Cap.Minutes != 0 || got.Cap.Version != 1 || got.Cap.Seq != 1 {
		t.Errorf("cap = %+v, want no minutes at version 1 from the head", got.Cap)
	}
	if got.Remaining() != 0 {
		t.Errorf("remaining = %d, want no minutes to log", got.Remaining())
	}
	if pending := got.Pending(); len(pending) != 0 {
		t.Errorf("pending = %v, want no threshold of a cap of no minutes", pending)
	}
	before := l.buf.Len()
	fired, err := got.Notify(l.app)
	if err != nil || len(fired) != 0 {
		t.Fatalf("Notify appended %d notices (%v), want none", len(fired), err)
	}
	if l.buf.Len() != before {
		t.Error("Notify wrote a line under a cap of no minutes")
	}

	l.notice(l.contract, 1, 75)
	if _, err := Fold(l.events()); err == nil {
		t.Fatal("Fold accepted a notice under a cap of no minutes")
	} else if !strings.Contains(err.Error(), "0 of 0 minutes logged") {
		t.Errorf("error %q should say nothing is logged under a cap of nothing", err)
	}
}

func TestNoticeBodyNamesOneThresholdOfTheCapInForce(t *testing.T) {
	ts := Thresholds()
	ts[0] = 1
	if again := Thresholds(); again[0] != 75 {
		t.Error("Thresholds hands out the slice the policy itself keeps")
	}

	got := newLedger(t, 40*hour).fold()
	body, err := got.NoticeBody(90)
	if err != nil {
		t.Fatalf("NoticeBody: %v", err)
	}
	key, err := NoticeKey(got.Contract, 1, 90)
	if err != nil {
		t.Fatalf("NoticeKey: %v", err)
	}
	if len(body) != 4 || body["contract"] != got.Contract || body["cap_version"] != int64(1) ||
		body["threshold"] != int64(90) || body["key"] != key {
		t.Errorf("body = %#v, want the 90%% notice of cap version 1 keyed %s", body, key)
	}

	apart := []struct {
		name      string
		contract  string
		version   int64
		threshold int64
	}{
		{"another cap version", got.Contract, 2, 90},
		{"another threshold", got.Contract, 1, 75},
		{"another contract", strings.Repeat("ab", 32), 1, 90},
	}
	for _, c := range apart {
		other, err := NoticeKey(c.contract, c.version, c.threshold)
		if err != nil {
			t.Fatalf("NoticeKey: %v", err)
		}
		if other == key {
			t.Errorf("the key of %s is the key of the 90%% notice of cap version 1", c.name)
		}
	}

	for _, threshold := range []int64{0, 50, 100} {
		if off, err := got.NoticeBody(threshold); err == nil {
			t.Errorf("NoticeBody(%d) returned %#v, want an error", threshold, off)
		} else if !strings.Contains(err.Error(), "not a notice threshold") {
			t.Errorf("error %q should say %d%% is not a notice threshold", err, threshold)
		}
	}
}

func TestNotifyFiresEveryReachedThresholdOnce(t *testing.T) {
	l := newLedger(t, 40*hour)
	l.log("2026-04-06", 38*hour)

	got := l.fold()
	if pending := got.Pending(); len(pending) != 2 || pending[0] != 75 || pending[1] != 90 {
		t.Fatalf("pending = %v, want both thresholds at 95%% of the cap", pending)
	}
	fired, err := got.Notify(l.app)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(fired) != 2 {
		t.Fatalf("Notify appended %d notices, want both thresholds", len(fired))
	}
	for i, e := range fired {
		if e.Type != EventNotice {
			t.Errorf("event %d is a %s, want an %s", i, e.Type, EventNotice)
		}
	}

	again := l.fold()
	if len(again.Notices) != 2 {
		t.Fatalf("got %d notices, want the two Notify appended", len(again.Notices))
	}
	for i, want := range []int64{75, 90} {
		if n := again.Notices[i]; n.Threshold != want || n.CapVersion != 1 || n.Logged != 38*hour {
			t.Errorf("notice %d = %+v, want the %d%% notice of cap version 1 at 2280 minutes", i, n, want)
		}
	}
	if again.Notices[0].Key == again.Notices[1].Key {
		t.Error("the two notices carry one idempotency key")
	}
	if left := again.Pending(); len(left) != 0 {
		t.Errorf("the fold left %v pending", left)
	}

	before := l.buf.Len()
	fired, err = again.Notify(l.app)
	if err != nil || len(fired) != 0 {
		t.Fatalf("Notify appended %d notices again (%v), want none", len(fired), err)
	}
	if l.buf.Len() != before {
		t.Errorf("the second run wrote %d bytes to the journal", l.buf.Len()-before)
	}
}

func TestACapRaiseApprovedWithoutEvidenceStillCounts(t *testing.T) {
	l := newLedger(t, 40*hour)
	l.raise("up", 60*hour)
	l.approve("up", client, nil)
	l.approve("up", contractor, nil)
	got := l.fold()
	if got.Cap.Minutes != 60*hour || got.Cap.Version != 2 || got.Cap.Seq != 4 {
		t.Errorf("cap = %+v, want 3600 minutes at version 2 from the approval at seq 4", got.Cap)
	}
	if got.Remaining() != 60*hour {
		t.Errorf("remaining = %d, want the whole raised cap", got.Remaining())
	}

	mixed := newLedger(t, 40*hour)
	mixed.raise("up", 50*hour)
	mixed.sign("up", client, clientKey)
	mixed.approve("up", contractor, nil)
	if c := mixed.fold().Cap; c.Minutes != 50*hour || c.Version != 2 {
		t.Errorf("cap = %+v, want 3000 minutes at version 2 under one signature and one sign-off", c)
	}
}

func TestWhatMovesNoCapPassesThrough(t *testing.T) {
	l := newLedger(t, 40*hour)
	l.add("price", EventProposed, map[string]any{"currency": eur, "ops": []any{
		map[string]any{"op": "reprice", "milestone": "m1", "amount": int64(70000)},
	}})
	l.approve("price", client, nil)
	l.add("", EventApproved, map[string]any{"by": stranger, "change_order": l.hash["price"]})
	l.decline("price", contractor)
	l.add("", EventProposed, map[string]any{"currency": eur})
	l.add("", EventProposed, map[string]any{"currency": eur, "ops": "none"})
	l.add("", EventProposed, map[string]any{"currency": eur, "ops": []any{OpSetCap}})
	l.add("", EventApproved, map[string]any{"by": client, "change_order": strings.Repeat("ab", 32)})
	l.add("", "milestone.delivered", map[string]any{"milestone": "m1"})

	got := l.fold()
	if got.Cap.Minutes != 40*hour || got.Cap.Version != 1 || got.Cap.Seq != 1 {
		t.Errorf("cap = %+v, want the cap of the head untouched", got.Cap)
	}
	if got.Logged != 0 || len(got.Entries) != 0 || len(got.Notices) != 0 {
		t.Errorf("fold = %+v, want nothing logged and no notice", got)
	}
}

func TestFoldRefusesAroundTheHeadAndTheApprovals(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) []journal.Event
		seq   int64
		want  string
	}{
		{
			name: "a second contract head",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.add("", EventOpened, head(60*hour))
				return l.events()
			},
			seq: 2, want: "already open",
		},
		{
			name: "a head whose parties are not an object",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["parties"] = []any{client, contractor}
				return openedLedger(t, h).events()
			},
			seq: 1, want: "not an object",
		},
		{
			name: "a head naming one party twice",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["parties"] = map[string]any{"client": client, "contractor": client}
				return openedLedger(t, h).events()
			},
			seq: 1, want: "more than one party",
		},
		{
			name: "a head naming a party with no name",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["parties"] = map[string]any{"client": client, "contractor": ""}
				return openedLedger(t, h).events()
			},
			seq: 1, want: "non-empty string",
		},
		{
			name: "a head whose cap is not an integer",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["nte_cap_minutes"] = "forty hours"
				return openedLedger(t, h).events()
			},
			seq: 1, want: "nte_cap_minutes of type string",
		},
		{
			name: "a head whose cap is negative",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["nte_cap_minutes"] = int64(-1)
				return openedLedger(t, h).events()
			},
			seq: 1, want: "negative nte_cap_minutes",
		},
		{
			name: "a head listing a key that is not hex",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				h["keys"] = map[string]any{client: "not-a-key", contractor: pubHex(contractorKey)}
				return openedLedger(t, h).events()
			},
			seq: 1, want: "lowercase hex",
		},
		{
			name: "an approval naming no party",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.raise("up", 60*hour)
				l.add("", EventApproved, map[string]any{"change_order": l.hash["up"]})
				return l.events()
			},
			seq: 3, want: "no by string",
		},
		{
			name: "an approval whose evidence is by another party",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.raise("up", 60*hour)
				l.approve("up", client, signObject(t, contractorKey, contractor, l.body["up"]))
				return l.events()
			},
			seq: 3, want: "on an event signed by",
		},
		{
			name: "an approval the head lists no key for",
			build: func(t *testing.T) []journal.Event {
				h := head(40 * hour)
				delete(h, "keys")
				l := openedLedger(t, h)
				l.raise("up", 60*hour)
				l.sign("up", client, clientKey)
				return l.events()
			},
			seq: 3, want: "lists no key",
		},
		{
			name: "a cap change order declined twice",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.raise("up", 60*hour)
				l.decline("up", client)
				l.decline("up", contractor)
				return l.events()
			},
			seq: 4, want: "already declined",
		},
		{
			name: "an approval after the change order was withdrawn",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.raise("up", 60*hour)
				l.add("", EventWithdrawn, map[string]any{"change_order": l.hash["up"]})
				l.sign("up", client, clientKey)
				return l.events()
			},
			seq: 4, want: "already withdrawn",
		},
		{
			name: "a change order setting the cap to what it already is",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.raise("same", 40*hour)
				l.sign("same", client, clientKey)
				l.sign("same", contractor, contractorKey)
				return l.events()
			},
			seq: 4, want: "at or below",
		},
		{
			name: "a cap op naming no minutes",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.add("", EventProposed, map[string]any{"currency": eur, "ops": []any{
					map[string]any{"op": OpSetCap},
				}})
				return l.events()
			},
			seq: 2, want: "op 0 has no minutes",
		},
		{
			name: "a cap op whose minutes are a string",
			build: func(t *testing.T) []journal.Event {
				l := newLedger(t, 40*hour)
				l.add("", EventProposed, map[string]any{"currency": eur, "ops": []any{
					map[string]any{"op": OpSetCap, "minutes": "sixty"},
				}})
				return l.events()
			},
			seq: 2, want: "op 0 has a minutes",
		},
		{
			name: "a notice before the contract is open",
			build: func(t *testing.T) []journal.Event {
				l := emptyLedger(t)
				l.add("", EventNotice, map[string]any{
					"contract": strings.Repeat("ab", 32), "cap_version": int64(1),
					"threshold": int64(75), "key": strings.Repeat("cd", 32),
				})
				return l.events()
			},
			seq: 1, want: "before contract.opened",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Fold(c.build(t))
			if err == nil {
				t.Fatalf("Fold returned %+v, want an error", got)
			}
			var nerr *Error
			if !errors.As(err, &nerr) {
				t.Fatalf("error %v is not a *nte.Error", err)
			}
			if nerr.Seq != c.seq {
				t.Errorf("seq = %d, want %d (%v)", nerr.Seq, c.seq, err)
			}
			if !strings.Contains(nerr.Msg, c.want) {
				t.Errorf("message %q should mention %q", nerr.Msg, c.want)
			}
			if got.Logged != 0 || len(got.Entries) != 0 || len(got.Notices) != 0 {
				t.Errorf("a refused fold returned %+v", got)
			}
		})
	}
}
