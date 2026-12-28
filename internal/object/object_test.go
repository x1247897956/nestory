package object

import "testing"

func TestDescribeEventIncludesReminder(t *testing.T) {
	d, err := Describe(Event)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range d.Properties {
		if p.Key == "reminder" {
			if p.Kind != "select" || p.Default != "none" || p.Mutation != "update" || len(p.Options) != 8 {
				t.Fatalf("reminder property = %+v", p)
			}
			return
		}
	}
	t.Fatal("reminder property missing")
}
