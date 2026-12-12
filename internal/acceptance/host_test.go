package acceptance

import "testing"

func TestAFloorIsReadFromTheHostsOwnRelease(t *testing.T) {
	for _, item := range []struct {
		release string
		floor   Floor
	}{
		{release: "NAME=\"Rocky Linux\"\nVERSION_ID=\"9.5\"\nPLATFORM_ID=\"platform:el9\"\n", floor: FloorEL9},
		{release: "NAME=\"Rocky Linux\"\nVERSION_ID=\"8.10\"\nPLATFORM_ID=\"platform:el8\"\n", floor: FloorEL8},
		{release: "NAME=\"Rocky Linux\"\nVERSION_ID=\"8.10\"\n", floor: FloorEL8},
	} {
		floor, err := ParseFloor(item.release)
		if err != nil {
			t.Fatalf("the release %q = %v", item.release, err)
		}
		if floor != item.floor {
			t.Fatalf("the release %q named the %s floor, want %s", item.release, floor, item.floor)
		}
	}
}

func TestAHostOfNoAdmittedFloorIsRefused(t *testing.T) {
	if _, err := ParseFloor("NAME=\"Fedora\"\nVERSION_ID=\"41\"\nPLATFORM_ID=\"platform:f41\"\n"); err == nil {
		t.Fatal("a host of no admitted floor named one")
	}
}
