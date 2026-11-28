package dockerc

import "sort"

// ComposeWait is a condition a container's start must wait for: every target
// (a container of Service) must be healthy (ConditionHealthy) or have exited
// with code 0 (ConditionCompleted). Only conditions that need waiting appear.
type ComposeWait struct {
	Service   string
	Condition string
	Targets   []string // full ids of the project's containers of Service
}

// ComposeStep is one container of a start order and what to wait for first.
type ComposeStep struct {
	Member ComposeMember
	Waits  []ComposeWait
}

// PlanComposeStart orders the members of one project for a start: a container
// comes after every container of the services its depends_on label names.
// Stop and remove use the same list reversed (ReverseSteps).
//
// It never fails and never loops. The input order does not matter: members are
// sorted by service, name and id first, and ties are always broken by that
// order, so the same project gives the same plan every time. A dependency on a
// service the project has no container for is ignored, and so is a dependency
// of a container on itself. A cycle is broken by placing the first remaining
// container (in the sorted order) as if its unplaced dependencies were
// satisfied; the edges that were cut are not waited for either.
func PlanComposeStart(members []ComposeMember) []ComposeStep {
	ms := append([]ComposeMember(nil), members...)
	sort.SliceStable(ms, func(i, j int) bool {
		a, b := ms[i], ms[j]
		switch {
		case a.Service != b.Service:
			return a.Service < b.Service
		case a.Name != b.Name:
			return a.Name < b.Name
		}
		return a.FullID < b.FullID
	})
	byService := map[string][]int{}
	for i, m := range ms {
		if m.Service != "" {
			byService[m.Service] = append(byService[m.Service], i)
		}
	}
	// deps[i] lists the members i must come after.
	deps := make([]map[int]bool, len(ms))
	for i, m := range ms {
		deps[i] = map[int]bool{}
		for _, d := range m.DependsOn {
			for _, j := range byService[d.Service] {
				if j != i {
					deps[i][j] = true
				}
			}
		}
	}
	placed := make([]bool, len(ms))
	steps := make([]ComposeStep, 0, len(ms))
	for len(steps) < len(ms) {
		next := -1
		for i := range ms {
			if placed[i] {
				continue
			}
			ready := true
			for j := range deps[i] {
				if !placed[j] {
					ready = false
					break
				}
			}
			if ready {
				next = i
				break
			}
		}
		if next < 0 { // a cycle: cut it at the first remaining container
			for i := range ms {
				if !placed[i] {
					next = i
					break
				}
			}
		}
		step := ComposeStep{Member: ms[next]}
		for _, d := range ms[next].DependsOn {
			if d.Condition != ConditionHealthy && d.Condition != ConditionCompleted {
				continue
			}
			var targets []string
			for _, j := range byService[d.Service] {
				if j != next && placed[j] {
					targets = append(targets, ms[j].FullID)
				}
			}
			if len(targets) > 0 {
				step.Waits = append(step.Waits, ComposeWait{Service: d.Service, Condition: d.Condition, Targets: targets})
			}
		}
		placed[next] = true
		steps = append(steps, step)
	}
	return steps
}

// ReverseSteps returns steps in the opposite order (a stop or remove order). The
// input is not changed.
func ReverseSteps(steps []ComposeStep) []ComposeStep {
	out := make([]ComposeStep, len(steps))
	for i, s := range steps {
		out[len(steps)-1-i] = s
	}
	return out
}
