// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package bench

import (
	"strings"
	"testing"
)

// The fixture is the experiment, so its properties are asserted rather than
// described. Every one of these tests exists because the benchmark was wrong at
// some point and the wrongness was invisible in the numbers.

func TestSnapshotHidesSubjects(t *testing.T) {
	s := NewFixture()
	interactive, _, dropped := s.Snapshot()
	full, _, _ := s.SnapshotFull()

	for _, subject := range s.Subjects {
		if strings.Contains(interactive, subject) {
			t.Errorf("subject %q is visible in the interactive snapshot; the whole difficulty of this fixture is that it is not", subject)
		}
		if !strings.Contains(full, subject) {
			t.Errorf("subject %q is missing from the full snapshot, so it is not on the page at all and the test above proves nothing", subject)
		}
	}
	if dropped == 0 {
		t.Error("the interactive filter dropped nothing, so the two renderings are the same and the test above proves nothing")
	}
}

func TestControlsAreUnnamed(t *testing.T) {
	// A named button can be found by reading the tree, which is the shortcut
	// the fixture exists to close off. This is the ADR-0002 shape: the labels
	// are in the container's text and nowhere else.
	for _, v := range []*Site{NewFixture(), v2site()} {
		snap, _, _ := v.Snapshot()
		for _, n := range parseNodes(snap) {
			if n.role == "button" && n.name != "" {
				t.Errorf("v%d: button %s carries the name %q; it should be an icon button with a tooltip",
					v.Version, n.ref, n.name)
			}
		}
	}
}

func TestEverySnapshotRefResolves(t *testing.T) {
	// The refs a snapshot hands out and the refs a call accepts have to be the
	// same refs. They were not, for one run of this harness, because the page
	// was renumbered in the renderer and Resolve read an unnumbered tree: every
	// call came back "element not found", every task failed in both arms, and
	// the report said the recall made no difference.
	for _, s := range []*Site{NewFixture(), v2site()} {
		snap, _, _ := s.Snapshot()
		for _, n := range parseNodes(snap) {
			if ok, _ := s.Resolve("@" + n.ref); !ok {
				t.Errorf("v%d: ref %s (%s [%s]) is in the snapshot but does not resolve", s.Version, n.ref, n.role, n.name)
			}
		}
	}
}

func TestRenderingIsStable(t *testing.T) {
	s := NewFixture()
	first, _, _ := s.Snapshot()
	for i := 0; i < 5; i++ {
		again, _, _ := s.Snapshot()
		if again != first {
			t.Fatalf("snapshot %d differs from the first; a benchmark over a page that renumbers itself measures noise", i)
		}
	}
}

func TestEveryContainerHasAStructuralSelector(t *testing.T) {
	// The property the whole strategy tier rests on. A read strategy is only
	// saved when its selector is compound structural CSS (ADR-0063), so a
	// fixture whose containers are reachable only by ref could never produce
	// a strategy and the tier would go unmeasured.
	//
	// A class-only selector is what the agent writes: the snapshot shows the
	// ARIA role, not the tag, so the class is the only structural handle the
	// agent can read off the page.
	for _, s := range []*Site{NewFixture(), v2site()} {
		snap, _, _ := s.Snapshot()
		seen := 0
		for _, n := range parseNodes(snap) {
			switch n.role {
			case "list", "toolbar", "region", "complementary", "navigation", "contentinfo", "generic":
			default:
				continue
			}
			if n.class == "" {
				t.Errorf("v%d: container %s [%s] carries no class; it cannot be addressed by a structural selector", s.Version, n.ref, n.name)
				continue
			}
			ok, text := s.Resolve("." + n.class)
			if !ok {
				t.Errorf("v%d: the class selector .%s does not resolve", s.Version, n.class)
				continue
			}
			if text == "" {
				t.Errorf("v%d: .%s resolves to nothing", s.Version, n.class)
			}
			seen++
		}
		if seen == 0 {
			t.Errorf("v%d: no container was found at all", s.Version)
		}
	}
}

func TestGuessSelectorsNeverResolve(t *testing.T) {
	// A guess that carries a value names one business object, not a shape, and
	// the fixture refuses it the way the extension's fail-closed resolver
	// does. If one of these worked, the failure tier would not be measured.
	s := NewFixture()
	for _, sel := range []string{
		`[data-message-subject="Standup notes"]`,
		"div.inbox",
		".gmail-list",
		"#message-list",
		`[data-thread-id="4471"]`,
		`ul[data-subject="Quarterly report"]`,
	} {
		if ok, _ := s.Resolve(sel); ok {
			t.Errorf("selector %q resolved; guessed selectors are supposed to be useless here, and if one works the rediscovery path is not being measured", sel)
		}
	}
}

func TestARoleSelectorFindsTheWrongContainer(t *testing.T) {
	// A structural guess is not useless in the sense of being refused — it
	// resolves to *something*. [role=list] finds the folder list, not the
	// message list, which is exactly why a guess cannot stand in for a
	// strategy: a strategy knows which container it means.
	s := NewFixture()
	ok, text := s.Resolve("[role=list]")
	if !ok {
		t.Fatal("[role=list] did not resolve; the fixture no longer answers role selectors")
	}
	if strings.Contains(text, "Quarterly report") {
		t.Error("[role=list] returned the messages; a role selector cannot say which list is meant")
	}
}

func TestRedeployBreaksEveryContainerPredicate(t *testing.T) {
	// This is the property the self-update half rests on. If a redesign left
	// the stored selectors resolving, the stale-strategy phase would measure
	// nothing and "a strategy goes stale" would be an untested claim.
	v1, v2 := NewFixture(), v2site()
	for _, name := range []string{v1.ListName, v1.folderName(), v1.toolbarName()} {
		if resolveOn(t, v2, "list", name) {
			t.Errorf("v2 still resolves list [%s]; the redesign is supposed to rename every container", name)
		}
		if resolveOn(t, v2, "toolbar", name) {
			t.Errorf("v2 still resolves toolbar [%s]; the redesign is supposed to rename every container", name)
		}
	}
	// The navigation keeps its name, and that is deliberate rather than an
	// oversight: a page that is *partly* unchanged is the harder case, and the
	// entry that survives must not be the one holding the mail.
	if !resolveOn(t, v2, "navigation", "Mailbox") {
		t.Error("v2 dropped the navigation's name too; a partially-stale page is the case worth testing")
	}
	if _, got := v2.Resolve("@" + firstRefOf(t, v2, "navigation", "Mailbox")); strings.Contains(got, "Quarterly report") {
		t.Error("the surviving navigation entry now returns the mail, so the stale strategy would still be right by accident")
	}
}

func TestTheRedesignBreaksTheStoredSelector(t *testing.T) {
	// The specific failure the stale phase measures: the class the strategy
	// was learned under is gone, so the stored selector resolves to nothing
	// while the page itself is perfectly readable.
	v1, v2 := NewFixture(), v2site()
	stored := "." + v1.ListClass
	if ok, _ := v1.Resolve(stored); !ok {
		t.Fatalf("the v1 selector %q does not resolve on v1", stored)
	}
	if ok, _ := v2.Resolve(stored); ok {
		t.Errorf("the v1 selector %q still resolves on v2; the redesign is supposed to break it", stored)
	}
	if ok, _ := v2.Resolve("." + v2.ListClass); !ok {
		t.Errorf("the v2 selector %q does not resolve on v2", "."+v2.ListClass)
	}
}

func TestTheLandmarksSurviveTheRedesign(t *testing.T) {
	// The coarse conditions a strategy carries do not change, only the
	// selector does. That is what makes the stale case interesting: the
	// strategy's conditions still hold, the agent tries it, and the read fails
	// — which is the failure the store's invalid feedback exists for.
	v1, v2 := NewFixture(), v2site()
	if v1.Landmarks() != v2.Landmarks() {
		t.Errorf("the landmark mask changed with the redesign (%q -> %q); the stale case is meant to be detected by the selector failing, not by the conditions",
			v1.Landmarks(), v2.Landmarks())
	}
	if v1.Landmarks() == "" {
		t.Error("the landmark mask is empty; the store's applicability test could never hold")
	}
}

func TestRowClickIsObservable(t *testing.T) {
	s := NewFixture()
	snap, _, _ := s.Snapshot()
	ref := s.RowRef(2)
	if ref == "" {
		t.Fatal("no ref for the third row")
	}
	if ok, _ := s.Resolve(ref); !ok {
		t.Fatalf("row ref %s does not resolve", ref)
	}
	_ = snap
	if !s.Unread[2] {
		t.Fatal("row 2 starts read, so the mark-read task has nothing to do")
	}
	if !s.Click(ref) {
		t.Fatal("clicking the row was rejected")
	}
	if s.Unread[2] {
		t.Error("clicking the row did not mark it read, so the task cannot be observed")
	}
	if s.Opened() != 2 {
		t.Errorf("opened row %d, want 2", s.Opened())
	}
}

func v2site() *Site {
	s := NewFixture()
	s.Redeploy()
	return s
}

func resolveOn(t *testing.T, s *Site, role, name string) bool {
	t.Helper()
	snap, _, _ := s.Snapshot()
	for _, n := range parseNodes(snap) {
		if n.role == role && n.name == name {
			_, got := s.Resolve("@" + n.ref)
			return got != ""
		}
	}
	return false
}

func firstRefOf(t *testing.T, s *Site, role, name string) string {
	t.Helper()
	snap, _, _ := s.Snapshot()
	for _, n := range parseNodes(snap) {
		if n.role == role && n.name == name {
			return n.ref
		}
	}
	t.Fatalf("no %s [%s] on the page", role, name)
	return ""
}

// A task's success check has to be able to fail, or the row measures nothing.
//
// "mark a named message as read" asked for "Welcome aboard", which is row 3 —
// and the fixture's unread set is {0, 2, 4}. The check is "!Unread[idx]", so it
// was already true before the click: any run that reached the click scored a
// success, and one of the numbers in the baseline table measured nothing at
// all, the way that flatters the memory.
//
// Asserted by running the task and requiring it to change the state, not by
// repeating the subject literal — a test that asserted against its own copy of
// the value passed with the bug still in place.
func TestTheMarkReadTaskActuallyMarksSomethingRead(t *testing.T) {
	var task Task
	found := false
	for _, candidate := range Tasks() {
		if candidate.Name == "mark a named message as read" {
			task = candidate
			found = true
		}
	}
	if !found {
		t.Fatal("the mark-read task does not exist")
	}

	site := NewFixture()
	before := make(map[int]bool, len(site.Unread))
	for k, v := range site.Unread {
		before[k] = v
	}
	snap, _, _ := site.Snapshot()

	sess := &Session{
		Site:    site,
		TabID:   1,
		Record:  func(string, string, bool, string) {},
		pending: snap,
	}

	if !task.Run(sess) {
		t.Fatal("the task failed against a fresh fixture, so this test cannot " +
			"distinguish a real success from a vacuous one")
	}

	changed := false
	for k, was := range before {
		if was && !site.Unread[k] {
			changed = true
		}
	}
	if !changed {
		t.Errorf("the task reported success without marking anything read, so its "+
			"success check is true before and after: %+v", site.Unread)
	}
}
