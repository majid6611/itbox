package carddavclient

import (
	"strings"
	"testing"

	"github.com/emersion/go-vcard"
)

func TestRoundTripKeepsFieldsThePortalDoesNotEdit(t *testing.T) {
	phoneCard := vcard.Card{}
	phoneCard.SetValue(vcard.FieldVersion, "3.0")
	phoneCard.SetValue(vcard.FieldUID, "u1")
	phoneCard.SetValue(vcard.FieldFormattedName, "Ann Lee")
	phoneCard.SetValue(vcard.FieldBirthday, "1990-04-02")
	phoneCard.SetValue(vcard.FieldAddress, ";;1 Main St;Calgary;AB;T2P;Canada")
	phoneCard.Add(vcard.FieldTelephone, &vcard.Field{Value: "403-555-0100", Params: vcard.Params{vcard.ParamType: {"CELL"}}})

	c := FromCard(phoneCard)
	if c.Name != "Ann Lee" || len(c.Phones) != 1 || c.Phones[0].Label != "mobile" {
		t.Fatalf("read wrong: %+v", c)
	}
	c.Name = "Ann Smith"
	c.Phones = append(c.Phones, LabeledValue{Label: "work", Value: "403-555-0200"})
	out := Encode(ToCard(c, phoneCard))
	for _, want := range []string{"VERSION:3.0", "FN:Ann Smith", "BDAY", "ADR", "403-555-0200", "UID:u1"} {
		if !strings.Contains(out, want) {
			t.Errorf("saved card is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Ann Lee") {
		t.Errorf("old name stayed on the card:\n%s", out)
	}
}

func TestNameFallsBackToSomethingReadable(t *testing.T) {
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, "u2")
	card.SetValue(vcard.FieldOrganization, "Acme Ltd")
	if got := FromCard(card).Name; got != "Acme Ltd" {
		t.Errorf("name = %q, want the company", got)
	}
	card = vcard.Card{}
	card.Add(vcard.FieldEmail, &vcard.Field{Value: "a@b.co"})
	if got := FromCard(card).Name; got != "a@b.co" {
		t.Errorf("name = %q, want the email", got)
	}
}

func TestNewCardIsVersion3WithUID(t *testing.T) {
	out := Encode(ToCard(Contact{UID: "u3", Name: "Bob"}, nil))
	if !strings.Contains(out, "VERSION:3.0") || !strings.Contains(out, "UID:u3") || !strings.Contains(out, "FN:Bob") {
		t.Errorf("bad card:\n%s", out)
	}
}
