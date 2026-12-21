package dto

import "testing"

func TestNonNil(t *testing.T) {
	t.Run("nil becomes an empty slice", func(t *testing.T) {
		got := NonNil[string](nil)
		if got == nil || len(got) != 0 {
			t.Fatalf("NonNil(nil) = %#v, want an empty non-nil slice", got)
		}
	})

	t.Run("an empty slice is returned as is", func(t *testing.T) {
		in := make([]string, 0, 4)
		got := NonNil(in)
		if got == nil || len(got) != 0 || cap(got) != 4 {
			t.Fatalf("NonNil(empty) = %#v (cap %d), want the same slice", got, cap(got))
		}
	})

	t.Run("a filled slice is returned as is", func(t *testing.T) {
		in := []int{1, 2}
		got := NonNil(in)
		if len(got) != 2 || &got[0] != &in[0] {
			t.Fatalf("NonNil(%v) = %v, want the same slice", in, got)
		}
	})
}
