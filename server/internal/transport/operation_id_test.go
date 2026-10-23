package transport

import "testing"

// The catalog assertions from this historical test live with the profile owner.
func TestAcceptedCatalogAndOperationIDs(t *testing.T) {
	for _, value := range []string{"7f2f48a6-2a4c-4f82-ab2f-35a991b913ef", "7f2f48a62a4c4f82ab2f35a991b913ef"} {
		if !validOperationID(value) {
			t.Fatalf("valid operation id %q rejected", value)
		}
	}
	if validOperationID("not-an-operation") {
		t.Fatal("invalid operation id accepted")
	}
}
