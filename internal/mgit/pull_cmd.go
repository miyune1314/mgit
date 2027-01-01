package mgit

import (
	"fmt"
)

func cmdPull(dir string, force bool) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	modified, added, deleted, local := diffLocal(dir, m)
	if len(modified)+len(added)+len(deleted) > 0 && !force {
		fatal("local changes present - push first or pull --force to overwrite")
	}
	// Incremental: compare-API fast path when it can describe the
	// change exactly, full tree otherwise. Either way only changed
	// blobs download. --force always takes the tree so local edits
	// and deletions are restored even where the remote did not move.
	var plan *pullPlan
	var head string
	if !force {
		plan, head = fetchComparePlan(m, local)
	}
	if plan != nil && m.BaseSHA != nil && head == *m.BaseSHA {
		emitPullUpToDate(m, head)
		return
	}
	if plan == nil {
		head = branchHead(m.Owner, m.Repo, m.Branch)
		if head == "" {
			fatal("remote branch %q is empty", m.Branch)
		}
		if m.BaseSHA != nil && head == *m.BaseSHA && !force {
			emitPullUpToDate(m, head)
			return
		}
		var localArg map[string]localFile
		if force {
			localArg = local
		}
		plan = planFromTree(m.Files, m.Modes, fetchTree(m.Owner, m.Repo, head), localArg)
	}
	applyPullPlan(m.Owner, m.Repo, dir, plan)
	m.BaseSHA = &head
	m.Files = plan.files
	m.Modes = plan.modes
	saveMeta(dir, m)
	renames := []map[string]any{}
	for _, r := range plan.renames {
		renames = append(renames, map[string]any{"from": r.from, "to": r.to})
	}
	if !emit(map[string]any{"pulled": true, "up_to_date": false,
		"owner": m.Owner, "repo": m.Repo, "branch": m.Branch, "sha": head,
		"updated": sortedKeys(plan.download), "removed": strs(plan.remove),
		"renamed": renames, "unchanged": plan.unchanged}) {
		fmt.Printf("pulled %s/%s@%s -> %s  [%d updated, %d removed, %d renamed, %d unchanged]\n",
			m.Owner, m.Repo, m.Branch, short(head),
			len(plan.download), len(plan.remove), len(plan.renames), plan.unchanged)
	}
}

func emitPullUpToDate(m *meta, head string) {
	if !emit(map[string]any{"pulled": false, "up_to_date": true,
		"owner": m.Owner, "repo": m.Repo, "branch": m.Branch, "sha": head}) {
		fmt.Println("already up to date")
	}
}
