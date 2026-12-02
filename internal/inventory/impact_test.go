package inventory

import (
	"github.com/szhjia/stackharbor/internal/control"
	"testing"
)

func TestSharedImpactPolicy(t *testing.T) {
	inv := Inventory{Partial: true, Sessions: []Session{{Identity: control.Identity{SessionID: "other", WorkspaceID: "w2"}, Root: "/other", Available: true}}, Resources: []Resource{{ID: "physical", References: []Reference{{SessionID: "self", Nodes: []NodeReference{{ID: "db", Role: "owner"}}}, {SessionID: "other", WorkspaceID: "w2", Nodes: []NodeReference{{ID: "app", Role: "consumer", Ownership: "session", State: "running"}, {ID: "db", Role: "owner", Ownership: "session", State: "available"}}}}}}}
	impact := SharedImpact(inv, "self", "stop", []string{"db"})
	if !impact.Partial || len(impact.Blockers) != 1 || impact.Blockers[0].Root != "/other" || len(impact.Resources) != 1 {
		t.Fatalf("%+v", impact)
	}
	for _, action := range []string{"start", "release", "close"} {
		if len(SharedImpact(inv, "self", action, []string{"db"}).Blockers) != 0 {
			t.Fatal(action)
		}
	}
	inv.Sessions[0].Available = false
	if len(SharedImpact(inv, "self", "restart", []string{"db"}).Blockers) != 0 {
		t.Fatal("unreachable claimed known")
	}
	inv.Sessions[0].Available = true
	inv.Resources[0].References[1].Nodes[0].Ownership = "observed"
	if len(SharedImpact(inv, "self", "stop", []string{"db"}).Blockers) != 0 {
		t.Fatal("observed consumer blocked")
	}
	inv.Resources[0].References[1].Nodes[0].Ownership = "session"
	inv.Resources[0].References[1].Nodes[0].State = "stopped"
	if len(SharedImpact(inv, "self", "stop", []string{"db"}).Blockers) != 0 {
		t.Fatal("stopped consumer blocked")
	}
}

func TestStoppingConsumerDoesNotClaimResourceMutation(t *testing.T) {
	inv := Inventory{Resources: []Resource{{ID: "db", IdentityKnown: true, References: []Reference{{SessionID: "self", Nodes: []NodeReference{{ID: "db", Role: "owner"}, {ID: "api", Role: "consumer"}}}}}}}
	if impact := SharedImpact(inv, "self", "stop", []string{"api"}); len(impact.Resources) != 0 {
		t.Fatalf("consumer stop does not stop its dependency: %+v", impact)
	}
}

func TestPlanImpactUsesOnlyActualStops(t *testing.T) {
	id := control.ContainerResourceID("endpoint", "container")
	owner := Reference{SessionID: "self", Nodes: []NodeReference{{ID: "db", Role: "owner"}}}
	consumer := Reference{SessionID: "other", Nodes: []NodeReference{{ID: "worker", Role: "consumer", Ownership: "session", State: "running"}}}
	inv := Inventory{
		Sessions:  []Session{{Identity: control.Identity{SessionID: "other"}, Available: true}},
		Resources: []Resource{{ID: id, Kind: "container", IdentityKnown: true, References: []Reference{owner, consumer}}},
	}
	p := control.Plan{SessionID: "self", Action: "restart", Affected: []string{"db", "api"}, Stop: &control.StopScope{Nodes: []string{"api"}}}
	if impact := PlanImpact(inv, p); len(impact.Blockers) != 0 || len(impact.Resources) != 1 {
		t.Fatalf("prerequisite should be shown but must not block: %+v", impact)
	}
	p.Stop.Containers = []string{id}
	// Fresh plan evidence can identify the container even when the stopping
	// workspace's periodic observation has not published it.
	inv.Resources[0].References = []Reference{consumer}
	if impact := PlanImpact(inv, p); len(impact.Blockers) != 1 || len(impact.Resources) != 1 {
		t.Fatalf("physical stop should be blocked: %+v", impact)
	}
}

func TestLegacyDockerEdgesAreConsumerReferences(t *testing.T) {
	id := control.Identity{SessionID: "other"}
	snapshot := control.Snapshot{
		Identity: id,
		Nodes: []control.Node{
			{ID: "worker", Ownership: "session", State: "running", DependencyResourceRefs: []string{"db-ref"}},
			{ID: "web", Ownership: "session", State: "running", DependsOn: []string{"worker"}},
		},
		Containers: []control.Container{{ID: "container", EndpointIdentity: "endpoint", ResourceRef: "db-ref"}},
	}
	inv := Project(Inventory{Sessions: []Session{{Identity: id, Available: true, Snapshot: &snapshot}}})
	p := control.Plan{SessionID: "self", Action: "all-stop", Stop: &control.StopScope{Containers: []string{control.ContainerResourceID("endpoint", "container")}}}
	if got := PlanImpact(inv, p); len(got.Blockers) != 1 || len(got.Blockers[0].NodeIDs) != 2 ||
		got.Blockers[0].NodeIDs[0] != "web" || got.Blockers[0].NodeIDs[1] != "worker" {
		t.Fatalf("lost direct or transitive legacy consumer: %+v", got)
	}
}
