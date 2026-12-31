package internal

import "testing"

func syncFixture(file, id, digest string, kbps int, bytes int64) SyncVersion {
	return SyncVersion{
		File: file, VideoID: id, Title: file, Artist: "Sample",
		Seconds: 90, Type: "mp3", Digest: digest, Kbps: kbps, Bytes: bytes,
	}
}

func TestSyncPlanDirections(t *testing.T) {
	left := []SyncVersion{syncFixture("local.mp3", "v1", "l", 128, 2), syncFixture("better.mp3", "v3", "diff1", 320, 4), syncFixture("same-l.mp3", "v4", "same", 320, 4)}
	right := []SyncVersion{syncFixture("remote.mp3", "v2", "r", 192, 3), syncFixture("worse.mp3", "v3", "diff2", 192, 3), syncFixture("same-r.mp3", "v4", "same", 320, 4)}
	for _, tc := range []struct {
		name, mode, policy                     string
		remove                                 bool
		local, remote, different, sameExpected string
	}{
		{"merge high", "merge", "quality", false, "toRight", "toLeft", "toRight", "skip"},
		{"merge local", "merge", "local", false, "toRight", "toLeft", "toRight", "skip"},
		{"merge remote", "merge", "target", false, "toRight", "toLeft", "toLeft", "skip"},
		{"merge both", "merge", "both", false, "toRight", "toLeft", "both", "skip"},
		{"push high", "toTarget", "quality", false, "toRight", "skip", "toRight", "skip"},
		{"push prefer remote", "toTarget", "target", true, "toRight", "deleteRight", "skip", "skip"},
		{"push keep both", "toTarget", "both", false, "toRight", "skip", "keepOnRight", "skip"},
		{"pull high", "fromTarget", "quality", false, "skip", "toLeft", "skip", "skip"},
		{"pull prefer remote deleting extras", "fromTarget", "target", true, "deleteLeft", "toLeft", "toLeft", "skip"},
		{"pull keep both", "fromTarget", "both", false, "skip", "toLeft", "keepOnLeft", "skip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := BuildSyncPlan(left, right, SyncOptions{Mode: tc.mode, Policy: tc.policy, Delete: tc.remove})
			if len(result) != 4 {
				t.Fatalf("wanted four kinds, got %v", result)
			}
			got := map[string]string{}
			for _, item := range result {
				got[item.Kind] = item.Action
			}
			if got["L"] != tc.local || got["R"] != tc.remote || got["diff"] != tc.different || got["same"] != tc.sameExpected {
				t.Fatalf("unexpected actions %v", got)
			}
		})
	}
}

func TestSyncPlanIdentityAndOverrides(t *testing.T) {
	left := syncFixture("Vang.mp3", "", "left", 192, 3)
	left.Title, left.Artist = "Tiếng Việt", "Ca Sĩ A"
	right := syncFixture("Tên khác.mp3", "", "right", 192, 4)
	right.Title, right.Artist, right.Seconds = " tiếng VIET ", "CA SI A", 92
	options := SyncOptions{Mode: "merge", Policy: "quality"}
	plan := BuildSyncPlan([]SyncVersion{left}, []SyncVersion{right}, options)
	if len(plan) != 1 || plan[0].Kind != "diff" || plan[0].Action != "toRight" {
		t.Fatalf("must match by title, artist and inclusive 2s tolerance, with local tie break: %+v", plan)
	}
	options.Manual = map[string]string{plan[0].Key: "skip"}
	if got := BuildSyncPlan([]SyncVersion{left}, []SyncVersion{right}, options); got[0].Action != "skip" {
		t.Fatalf("manual override ignored: %+v", got)
	}
	options.Manual[plan[0].Key] = "deleteLeft"
	if got := BuildSyncPlan([]SyncVersion{left}, []SyncVersion{right}, options); got[0].Action != "toRight" {
		t.Fatalf("invalid manual override accepted: %+v", got)
	}
	right.Seconds = 92.01
	if got := BuildSyncPlan([]SyncVersion{left}, []SyncVersion{right}, options); len(got) != 2 {
		t.Fatalf("match incorrectly outside duration tolerance: %+v", got)
	}
	left.VideoID, right.VideoID = "actual-id", "different-id"
	right.Seconds = 90
	if got := BuildSyncPlan([]SyncVersion{left}, []SyncVersion{right}, options); len(got) != 2 {
		t.Fatalf("different YouTube IDs matched on tags: %+v", got)
	}
}

func TestSyncPlanFindsExactVersionsBeforeConflicts(t *testing.T) {
	left := []SyncVersion{syncFixture("first.mp3", "v", "1", 320, 4), syncFixture("second.mp3", "v", "2", 128, 2)}
	right := []SyncVersion{syncFixture("second.mp3", "v", "2", 128, 2), syncFixture("first.mp3", "v", "1", 320, 4)}
	plan := BuildSyncPlan(left, right, SyncOptions{Mode: "merge", Policy: "both"})
	if len(plan) != 2 || plan[0].Kind != "same" || plan[1].Kind != "same" {
		t.Fatalf("repeat sync on two identical versions should be a no-op: %+v", plan)
	}
}
