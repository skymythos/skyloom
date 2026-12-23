package identity

import (
	"reflect"
	"testing"
)

func TestFilterUUIDStrings(t *testing.T) {
	first := "11111111-1111-4111-8111-111111111111"
	second := "22222222-2222-4222-8222-222222222222"
	got := filterUUIDStrings([]string{
		"Platform",
		"system",
		"user@example.com",
		"张三",
		"",
		"  " + first + " ",
		first,
		second,
	})
	want := []string{first, second}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterUUIDStrings() = %v, want %v", got, want)
	}
}
