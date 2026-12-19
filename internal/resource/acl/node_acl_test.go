package acl

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"go.ytsaurus.tech/yt/go/yt"
)

func TestMergeACLAddsOnlyMissingDesiredACE(t *testing.T) {
	existing := ace("allow", []string{"users"}, []string{yt.PermissionRead})
	added := ace("allow", []string{"admins"}, []string{yt.PermissionRead, yt.PermissionWrite})

	mergedACL, createdACL := mergeACL([]yt.ACE{existing}, []yt.ACE{existing, added}, nil)

	assertACL(t, mergedACL, []yt.ACE{existing, added})
	assertACL(t, createdACL, []yt.ACE{added})
}

func TestMergeACLReplacesOnlyPreviouslyCreatedACE(t *testing.T) {
	preexisting := ace("allow", []string{"users"}, []string{yt.PermissionRead})
	oldCreated := ace("allow", []string{"admins"}, []string{yt.PermissionRead})
	keptCreated := ace("deny", []string{"guests"}, []string{yt.PermissionWrite})
	newCreated := ace("allow", []string{"operators"}, []string{yt.PermissionUse})

	currentACL := []yt.ACE{preexisting, oldCreated, keptCreated}
	desiredACL := []yt.ACE{preexisting, keptCreated, newCreated}
	createdACL := []yt.ACE{oldCreated, keptCreated}

	mergedACL, nextCreatedACL := mergeACL(currentACL, desiredACL, createdACL)

	assertACL(t, mergedACL, []yt.ACE{preexisting, keptCreated, newCreated})
	assertACL(t, nextCreatedACL, []yt.ACE{keptCreated, newCreated})
}

func TestRemoveACLRemovesOnlyCreatedACE(t *testing.T) {
	preexisting := ace("allow", []string{"users"}, []string{yt.PermissionRead})
	created := ace("allow", []string{"admins"}, []string{yt.PermissionRead})
	unrelated := ace("deny", []string{"guests"}, []string{yt.PermissionWrite})

	acl, changed := removeACL([]yt.ACE{preexisting, created, unrelated}, []yt.ACE{created})

	if !changed {
		t.Fatal("expected ACL to change")
	}
	assertACL(t, acl, []yt.ACE{preexisting, unrelated})
}

func TestCreatedACLPrivateStateRoundTrips(t *testing.T) {
	ctx := context.Background()
	private := fakeNodeACLPrivate{}
	want := []yt.ACE{
		ace("allow", []string{"admins", "users"}, []string{yt.PermissionRead, yt.PermissionWrite}),
	}

	diags := setCreatedACL(ctx, private, want)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	got, ok, diags := getCreatedACL(ctx, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !ok {
		t.Fatal("expected created ACL to be present")
	}
	assertACL(t, got, want)
}

func TestCreatedACLPrivateStateNormalizesNilACL(t *testing.T) {
	ctx := context.Background()
	private := fakeNodeACLPrivate{}

	diags := setCreatedACL(ctx, private, nil)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	got, ok, diags := getCreatedACL(ctx, private)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !ok {
		t.Fatal("expected created ACL to be present")
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty ACL, got %#v", got)
	}
}

func TestCreatedACLPrivateStateRejectsInvalidJSON(t *testing.T) {
	_, ok, diags := getCreatedACL(context.Background(), fakeNodeACLPrivate{
		nodeACLCreatedACLStateKey: []byte("not-json"),
	})
	if ok {
		t.Fatal("invalid payload must not be returned as present")
	}
	if !diags.HasError() {
		t.Fatal("expected diagnostics for invalid payload")
	}
}

func TestFilterExistingACLDropsMissingCreatedEntries(t *testing.T) {
	kept := ace("allow", []string{"admins"}, []string{yt.PermissionRead})
	removed := ace("allow", []string{"operators"}, []string{yt.PermissionWrite})
	unrelated := ace("deny", []string{"guests"}, []string{yt.PermissionRead})

	got := filterExistingACL([]yt.ACE{kept, removed}, []yt.ACE{unrelated, kept})

	assertACL(t, got, []yt.ACE{kept})
}

func TestACEEqualIgnoresSubjectsAndPermissionsOrder(t *testing.T) {
	a := ace("allow", []string{"users", "admins"}, []string{yt.PermissionRead, yt.PermissionWrite})
	b := ace("allow", []string{"admins", "users"}, []string{yt.PermissionWrite, yt.PermissionRead})

	if !aceEqual(a, b) {
		t.Fatalf("expected ACEs to be equal:\n%#v\n%#v", a, b)
	}
}

func TestACEEqualDistinguishesVital(t *testing.T) {
	noVital := ace("allow", []string{"consumer"}, []string{yt.PermissionRegisterQueueConsumer})
	vitalFalse1 := ace("allow", []string{"consumer"}, []string{yt.PermissionRegisterQueueConsumer})
	vitalFalse1.Vital = boolPtr(false)
	vitalFalse2 := ace("allow", []string{"consumer"}, []string{yt.PermissionRegisterQueueConsumer})
	vitalFalse2.Vital = boolPtr(false)
	vitalTrue := ace("allow", []string{"consumer"}, []string{yt.PermissionRegisterQueueConsumer})
	vitalTrue.Vital = boolPtr(true)

	if aceEqual(noVital, vitalFalse1) {
		t.Fatal("expected nil Vital and false Vital to differ")
	}
	if aceEqual(noVital, vitalTrue) {
		t.Fatal("expected nil Vital and true Vital to differ")
	}
	if aceEqual(vitalFalse1, vitalTrue) {
		t.Fatal("expected false Vital and true Vital to differ")
	}
	if !aceEqual(vitalFalse1, vitalFalse2) {
		t.Fatal("expected two distinct false Vital pointers to be equal")
	}
}

func TestMergeAndPrivateStatePreserveVitalQueueConsumerACEs(t *testing.T) {
	ctx := context.Background()

	manualGrant := ace("allow", []string{"manual_sa"}, []string{yt.PermissionRegisterQueueConsumer})
	manualGrant.Vital = boolPtr(true)

	managedNonVital := ace("allow", []string{"tf_sa"}, []string{yt.PermissionRegisterQueueConsumer})
	managedNonVital.Vital = boolPtr(false)

	managedVital := ace("allow", []string{"tf_sa"}, []string{yt.PermissionRegisterQueueConsumer})
	managedVital.Vital = boolPtr(true)

	mergedACL, createdACL := mergeACL([]yt.ACE{manualGrant}, []yt.ACE{managedNonVital}, nil)
	assertACLWithVital(t, mergedACL, []yt.ACE{manualGrant, managedNonVital})
	assertACLWithVital(t, createdACL, []yt.ACE{managedNonVital})

	private := fakeNodeACLPrivate{}
	if diags := setCreatedACL(ctx, private, createdACL); diags.HasError() {
		t.Fatalf("setCreatedACL diagnostics: %v", diags)
	}
	restoredCreated, ok, diags := getCreatedACL(ctx, private)
	if diags.HasError() || !ok {
		t.Fatalf("getCreatedACL failed: ok=%v diags=%v", ok, diags)
	}
	assertACLWithVital(t, restoredCreated, createdACL)

	updatedACL, nextCreatedACL := mergeACL(mergedACL, []yt.ACE{managedVital}, restoredCreated)
	assertACLWithVital(t, updatedACL, []yt.ACE{manualGrant, managedVital})
	assertACLWithVital(t, nextCreatedACL, []yt.ACE{managedVital})

	afterRemove, changed := removeACL(updatedACL, nextCreatedACL)
	if !changed {
		t.Fatal("expected removeACL to report change")
	}
	assertACLWithVital(t, afterRemove, []yt.ACE{manualGrant})
}

func TestNodeACLLockSerializesSamePath(t *testing.T) {
	firstLocked := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondAttempted := make(chan struct{})
	secondLocked := make(chan struct{})

	go func() {
		unlock := lockNodeACL("//home/project")
		close(firstLocked)
		<-releaseFirst
		unlock()
	}()

	<-firstLocked

	go func() {
		close(secondAttempted)
		unlock := lockNodeACL("//home/project")
		defer unlock()
		close(secondLocked)
	}()

	<-secondAttempted
	time.Sleep(10 * time.Millisecond)
	select {
	case <-secondLocked:
		t.Fatal("expected second lock acquisition to block")
	default:
	}

	close(releaseFirst)

	select {
	case <-secondLocked:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for second lock acquisition")
	}
}

type fakeNodeACLPrivate map[string][]byte

func (p fakeNodeACLPrivate) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return p[key], nil
}

func (p fakeNodeACLPrivate) SetKey(_ context.Context, key string, value []byte) diag.Diagnostics {
	p[key] = value
	return nil
}

func ace(action yt.SecurityAction, subjects []string, permissions []string) yt.ACE {
	return yt.ACE{
		Action:          action,
		Subjects:        subjects,
		Permissions:     permissions,
		InheritanceMode: InheritanceModeObjectAndDescendants,
	}
}

func assertACL(t *testing.T, actual, expected []yt.ACE) {
	t.Helper()

	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("unexpected ACL:\nactual:   %#v\nexpected: %#v", actual, expected)
	}
}
