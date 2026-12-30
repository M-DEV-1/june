package memory

import "testing"

// An update goes into the thread it names only when the two are about one thing. Otherwise it gets a thread of its own, however fresh the named one is.
func TestSameThroughline(t *testing.T) {
	threads := []Thread{{ID: 4, Subject: "parcel redelivery"}, {ID: 5, Subject: "भुगतान की रसीद"}}
	for _, c := range []struct {
		id      int64
		subject string
		same    bool
	}{
		{4, "parcel redelivery", true}, {4, "Parcels to the office", true}, {4, "holiday party plans", false}, {4, "", true},
		{5, "भुगतान", true}, {5, "शादी की तैयारी", false}, {5, "parcel", false}, {9, "anything", true}, {0, "anything", true},
	} {
		if got := sameThroughline(ThreadUpdate{ID: c.id, Subject: c.subject}, threads); got != c.same {
			t.Errorf("%q into thread %d = %v", c.subject, c.id, got)
		}
	}
}
