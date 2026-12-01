package billable

import (
	"errors"
	"strings"
	"testing"

	"github.com/polycratia/engageledger/journal"
)

// unopened writes a journal that carries no contract head.
func unopened(t *testing.T) *ledger {
	t.Helper()
	l := &ledger{t: t, hash: map[string]string{}}
	l.app = journal.NewAppender(&l.buf)
	return l
}

func TestManualBodyRefusesALineThatCannotBeBilled(t *testing.T) {
	order := strings.Repeat("ab", 32)
	body, err := ManualBody(25000, "rush courier", order)
	if err != nil {
		t.Fatalf("ManualBody: %v", err)
	}
	if len(body) != 3 || body["amount"] != int64(25000) || body["note"] != "rush courier" || body["change_order"] != order {
		t.Errorf("body = %#v, want the amount, the note and the change order", body)
	}

	cases := []struct {
		name   string
		amount int64
		note   string
		order  string
		want   string
	}{
		{"a line that bills nothing", 0, "rush courier", order, "bills no minor units"},
		{"a negative amount", -25000, "rush courier", order, "negative amount"},
		{"a line with no note", 25000, "", order, "empty note"},
		{"a line referencing no change order", 25000, "rush courier", "", "empty change_order"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ManualBody(c.amount, c.note, c.order)
			if err == nil {
				t.Fatalf("ManualBody returned %#v, want an error", got)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q should mention %q", err, c.want)
			}
		})
	}
}

func TestAManualEventTheFoldWillNotRead(t *testing.T) {
	order := strings.Repeat("ab", 32)
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{
			"a line carrying a key beyond the three",
			map[string]any{"amount": int64(25000), "note": "rush courier", "change_order": order, "tax_rate": int64(19)},
			"want amount, note and change_order",
		},
		{
			"a line carrying no amount",
			map[string]any{"note": "rush courier", "change_order": order},
			"carries 2 keys",
		},
		{
			"a line whose amount is a string",
			map[string]any{"amount": "250.00", "note": "rush courier", "change_order": order},
			"want an integer in minor units",
		},
		{
			"a line whose note is not a string",
			map[string]any{"amount": int64(25000), "note": int64(7), "change_order": order},
			"no note string",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newLedger(t, head(billing(rate)))
			l.add("", EventManual, c.body)
			got, err := l.tryRead()
			if err == nil {
				t.Fatalf("Read returned %+v, want an error", got)
			}
			var berr *Error
			if !errors.As(err, &berr) {
				t.Fatalf("error %v is not a *billable.Error", err)
			}
			if berr.Seq != 2 || berr.Type != EventManual {
				t.Errorf("error = %+v, want the manual line at seq 2", berr)
			}
			if !strings.Contains(berr.Msg, c.want) {
				t.Errorf("message %q should mention %q", berr.Msg, c.want)
			}
		})
	}

	early := unopened(t)
	early.add("", EventManual, map[string]any{"amount": int64(25000), "note": "rush courier", "change_order": order})
	_, err := early.tryRead()
	if err == nil {
		t.Fatal("Read accepted a manual line that arrives before the contract head")
	}
	if !strings.Contains(err.Error(), "before contract.opened") {
		t.Errorf("error %q should say the line arrives before the head", err)
	}
}

func TestEachBillableEventCarriesOnlyTheKeysOfItsKind(t *testing.T) {
	cases := []struct {
		name  string
		event Event
		keys  []string
	}{
		{
			"a milestone line",
			Event{Kind: KindMilestone, Currency: eur, Amount: 100000, Milestone: "m1",
				Month: "2026-04", Minutes: 60, Rate: rate, Note: "rush courier"},
			[]string{"kind", "currency", "amount", "milestone"},
		},
		{
			"a time line",
			Event{Kind: KindTime, Currency: eur, Amount: rate, Month: "2026-04", Minutes: 60,
				Rate: rate, Milestone: "m1", ChangeOrder: "abc"},
			[]string{"kind", "currency", "amount", "month", "minutes", keyRate},
		},
		{
			"a manual line",
			Event{Kind: KindManual, Currency: eur, Amount: 25000, Note: "rush courier",
				ChangeOrder: "abc", Milestone: "m1", Minutes: 60},
			[]string{"kind", "currency", "amount", "change_order", "note"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			obj := c.event.Object()
			if len(obj) != len(c.keys) {
				t.Errorf("object = %#v, want the keys %v alone", obj, c.keys)
			}
			for _, key := range c.keys {
				if _, carries := obj[key]; !carries {
					t.Errorf("object = %#v, want it to carry %s", obj, key)
				}
			}
			for _, key := range invoicing {
				if _, carries := obj[key]; carries {
					t.Errorf("object carries %s, which belongs to an invoice", key)
				}
			}
		})
	}
}

func TestARateThatLeavesTheExactIntegerRangeIsRefused(t *testing.T) {
	l := newLedger(t, head(billing(maxAmount)))
	l.log("2026-04-06", 60)
	got, err := Derive(l.read())
	if err == nil {
		t.Fatalf("Derive returned %+v, want an error", got)
	}
	if !strings.Contains(err.Error(), "exact integer range") {
		t.Errorf("error %q should say the amount leaves the exact integer range", err)
	}
}

func TestTheMonthsOfLoggedTimeComeOutInRisingOrder(t *testing.T) {
	l := newLedger(t, head(billing(6000)))
	for _, date := range []string{"2026-05-04", "2026-04-07", "2026-04-06"} {
		l.log(date, 60)
	}
	got := l.derive()
	if len(got) != 2 {
		t.Fatalf("derived %+v, want one line per month", got)
	}
	if e := got[0]; e.Month != "2026-04" || e.Minutes != 120 || e.Amount != 12000 {
		t.Errorf("event = %+v, want the two hours of April at 6000", e)
	}
	if e := got[1]; e.Month != "2026-05" || e.Minutes != 60 || e.Amount != 6000 {
		t.Errorf("event = %+v, want the hour of May at 6000", e)
	}
}
