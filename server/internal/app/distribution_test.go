package app

import "testing"

func TestPaymentSKUDefinesImmutableGrant(t *testing.T) {
	for _, test := range []struct {
		name string
		sku  string
		want int64
	}{
		{name: "existing SKU", sku: "crystals.30", want: 30},
		{name: "versioned product", sku: "crystals.10.v2", want: 10},
		{name: "exact transport limit", sku: "crystals.9007199254740991", want: maxPaymentBalance},
		{name: "over transport limit", sku: "crystals.9007199254740992"},
		{name: "untyped vendor ID", sku: "pack30"},
		{name: "alternative decimal spelling", sku: "crystals.030"},
		{name: "explicit sign", sku: "crystals.+30"},
		{name: "negative", sku: "crystals.-30"},
		{name: "zero", sku: "crystals.0"},
		{name: "empty version", sku: "crystals.30."},
	} {
		t.Run(test.name, func(t *testing.T) {
			if actual := paymentCrystals(test.sku); actual != test.want {
				t.Fatalf("crystals for %q = %d, want %d", test.sku, actual, test.want)
			}
		})
	}
}
