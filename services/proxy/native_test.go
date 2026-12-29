package proxy

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestRollbackGeneration(t *testing.T) {
	old := binding{Project: "one", Service: "app", Hosts: []string{"one.test"}, Generation: "old"}
	ours := old
	ours.Generation = "ours"
	other := binding{Project: "two", Hosts: []string{"two.test"}, Generation: "other"}
	table := func(rows ...binding) []byte {
		data, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	c := change{generation: "ours", removed: []binding{old}, before: table(old), after: table(ours)}
	got, changed, err := c.restore(table(ours, other))
	if err != nil || !changed || !bytes.Equal(got, table(other, old)) {
		t.Fatal(string(got), changed, err)
	}
	newer := ours
	newer.Generation = "successful"
	if _, changed, err = c.restore(table(newer)); err != nil || changed {
		t.Fatal("overwrote newer preparation", err)
	}
}
