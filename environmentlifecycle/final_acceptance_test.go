package environmentlifecycle

import (
	"context"
	"sync"
	"testing"

	"github.com/joshyorko/rcc/common"
)

func TestTwoIndependentAcquirersConvergeOnOneMaterialization(t *testing.T) {
	_, remote, digest := publishedFixture(t)
	previousHome := common.Product.Home()
	previousShared := common.SharedHolotree
	common.Product.ForceHome(t.TempDir())
	common.SharedHolotree = false
	t.Cleanup(func() { common.Product.ForceHome(previousHome); common.SharedHolotree = previousShared })
	results := make([]AcquireResult, 2)
	errs := make([]error, 2)
	var group sync.WaitGroup
	for i := range results {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			results[i], errs[i] = NewAcquirer().Acquire(context.Background(), AcquireRequest{ArtifactDigest: digest, Provider: remote})
		}(i)
	}
	group.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("acquirer %d: %v", i, e)
		}
	}
	if results[0].MaterializationID != results[1].MaterializationID || results[0].Path != results[1].Path {
		t.Fatalf("convergence failed: %+v %+v", results[0], results[1])
	}
}

func TestRepairVsAcquireRestoresSameDigest(t *testing.T) {
	fixture, remote, digest := publishedFixture(t)
	_ = fixture
	previousHome := common.Product.Home()
	previousShared := common.SharedHolotree
	common.Product.ForceHome(t.TempDir())
	common.SharedHolotree = false
	t.Cleanup(func() { common.Product.ForceHome(previousHome); common.SharedHolotree = previousShared })
	materialization, err := NewAcquirer().Acquire(context.Background(), AcquireRequest{ArtifactDigest: digest, Provider: remote})
	if err != nil {
		t.Fatal(err)
	}
	path := materialization.Path
	if err := removeMaterialization(path); err != nil {
		t.Fatal(err)
	}
	report, err := RepairFromProvider(context.Background(), digest, remote)
	if err != nil {
		t.Fatal(err)
	}
	if report.Verification.Digest != digest {
		t.Fatalf("repair digest=%v", report.Verification.Digest)
	}
}

func TestLeaseLoserCannotDeleteAnotherLeasesState(t *testing.T) {
	m := acquiredMaterialization(t)
	materializer := NewLocalMaterializer()
	first, err := materializer.Lease(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	second, err := materializer.Lease(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if err := materializer.Release(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := readLease(second.ArtifactDigest, second.ID); err != nil {
		t.Fatalf("loser deleted winner lease: %v", err)
	}
	_ = materializer.Release(context.Background(), second)
}

func TestLeaseReleaseRejectsChangedLeaseSnapshot(t *testing.T) {
	materialization := acquiredMaterialization(t)
	materializer := NewLocalMaterializer()
	lease, err := materializer.Lease(context.Background(), materialization)
	if err != nil {
		t.Fatal(err)
	}

	changed := lease
	changed.OwnerStart += "-changed"
	if err := materializer.Release(context.Background(), changed); err == nil {
		t.Fatal("release accepted a changed lease snapshot")
	}
	if stored, err := readLease(lease.ArtifactDigest, lease.ID); err != nil || !leasesEqual(stored, lease) {
		t.Fatalf("stored lease after rejected release = %+v, %v", stored, err)
	}
	if err := materializer.Release(context.Background(), lease); err != nil {
		t.Fatal(err)
	}
}
