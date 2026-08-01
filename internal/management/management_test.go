package management

import "testing"

func TestCursorRoundTripAndRejectsMalformedValues(t *testing.T) {
	want := Cursor{TimeMS: 1234, ID: "message-01"}
	got, err := DecodeCursor(EncodeCursor(want))
	if err != nil || got == nil || *got != want {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
	for _, value := range []string{"not-base64!", EncodeCursor(Cursor{}), "e30"} {
		if _, err := DecodeCursor(value); err != ErrInvalid {
			t.Fatalf("DecodeCursor(%q) error = %v", value, err)
		}
	}
}
