// Command weave_report runs a fixed, deterministic field sequence through
// task.FieldWeavePlanner and prints the mode/reason sequences requested by
// the batch62-go-game-av-04 handoff: slow/motion patterns, the budget
// exhaustion degradation list and the next frame number after a snapshot
// restore.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	impl "gsb/batch62-go-game-av-04"
)

type frameInput struct {
	top    int
	bottom int
}

type row struct {
	frame  int
	top    int
	bottom int
	motion int
	cut    int
	mode   string
	reason string
	fields string
}

func mustPlanner(cfg impl.WeaveConfig) *impl.FieldWeavePlanner {
	p, err := impl.NewFieldWeavePlanner(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad config %+v: %v\n", cfg, err)
		os.Exit(1)
	}
	return p
}

func submitPair(p *impl.FieldWeavePlanner, frame int, top, bottom int, valid ...bool) {
	topValid, bottomValid := true, true
	if len(valid) == 2 {
		topValid, bottomValid = valid[0], valid[1]
	}
	if err := p.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityTop, Motion: top, Valid: topValid}); err != nil {
		fmt.Fprintf(os.Stderr, "submit top frame %d: %v\n", frame, err)
		os.Exit(1)
	}
	if err := p.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityBottom, Motion: bottom, Valid: bottomValid}); err != nil {
		fmt.Fprintf(os.Stderr, "submit bottom frame %d: %v\n", frame, err)
		os.Exit(1)
	}
}

func parityName(parity impl.FieldParity) string {
	switch parity {
	case impl.ParityTop:
		return "Top"
	case impl.ParityBottom:
		return "Bottom"
	default:
		return fmt.Sprintf("Parity(%d)", int(parity))
	}
}

func fieldsString(fields []impl.FieldParity) string {
	names := make([]string, 0, len(fields))
	for _, parity := range fields {
		names = append(names, parityName(parity))
	}
	return "[" + strings.Join(names, " ") + "]"
}

func modeLetter(mode impl.PlanMode) string {
	if mode == impl.ModeWeave {
		return "W"
	}
	return "S"
}

func planRow(plan impl.FramePlan, top, bottom int) row {
	cut := top - bottom
	if cut < 0 {
		cut = -cut
	}
	return row{
		frame:  plan.Frame,
		top:    top,
		bottom: bottom,
		motion: plan.Motion,
		cut:    cut,
		mode:   modeLetter(plan.Mode),
		reason: plan.Reason,
		fields: fieldsString(plan.Fields),
	}
}

func printTable(title string, rows []row) {
	fmt.Printf("\n%s\n", title)
	fmt.Println("frame | top bot | motion | cut | mode | reason                 | fields")
	fmt.Println(strings.Repeat("-", 92))
	pattern := make([]string, 0, len(rows))
	reasons := make([]string, 0, len(rows))
	for _, r := range rows {
		fmt.Printf("  %4d | %3d %3d | %6d | %3d |  %s   | %-22s | %s\n",
			r.frame, r.top, r.bottom, r.motion, r.cut, r.mode, r.reason, r.fields)
		pattern = append(pattern, r.mode)
		reasons = append(reasons, r.reason)
	}
	fmt.Printf("PATTERN   : %s\n", strings.Join(pattern, " "))
	fmt.Printf("REASONS   : %s\n", strings.Join(reasons, ", "))
}

// sectionSlowMotion runs the slow then motion sequence with the weave budget
// unlimited so every eligible frame weaves and every forced single carries its
// precise cause.
func sectionSlowMotion() {
	cfg := impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       10,
		MaxWeavesPerWindow: 0, // unlimited
	}
	fmt.Println("==================================================================")
	fmt.Println("SECTION 1 - slow segment + motion segment (budget unlimited)")
	fmt.Printf("CONFIG    : Order=TopFirst MotionThreshold=%d CutDelta=%d WindowFrames=%d MaxWeavesPerWindow=%d(unlimited)\n",
		cfg.MotionThreshold, cfg.CutDelta, cfg.WindowFrames, cfg.MaxWeavesPerWindow)

	sequence := []frameInput{
		{8, 10},  // 0 slow
		{12, 10}, // 1 slow
		{6, 9},   // 2 slow
		{14, 11}, // 3 slow
		{10, 12}, // 4 slow
		{7, 8},   // 5 slow
		{70, 65}, // 6 high motion (max 70 > 50)
		{8, 49},  // 7 cut (gap 41 > 40, max 49 <= 50)
		{90, 85}, // 8 high motion
		{5, 46},  // 9 cut (gap 41 > 40)
		{55, 50}, // 10 high motion (max 55 > 50; bottom equals threshold)
		{30, 30}, // 11 back to slow -> weave again
	}

	p := mustPlanner(cfg)
	rows := make([]row, 0, len(sequence))
	for frame, input := range sequence {
		submitPair(p, frame, input.top, input.bottom)
		plan, err := p.PlanFrame(frame)
		if err != nil {
			fmt.Fprintf(os.Stderr, "PlanFrame(%d): %v\n", frame, err)
			os.Exit(1)
		}
		rows = append(rows, planRow(plan, input.top, input.bottom))
	}
	printTable("MODE / REASON SEQUENCE (frames 0-5 slow, frames 6-10 motion, frame 11 recovery)", rows)

	slowPattern := make([]string, 0, 6)
	motionPattern := make([]string, 0, 6)
	for _, r := range rows[:6] {
		slowPattern = append(slowPattern, r.mode+":"+r.reason)
	}
	for _, r := range rows[6:12] {
		motionPattern = append(motionPattern, fmt.Sprintf("%d%s:%s", r.frame, r.mode, r.reason))
	}
	fmt.Printf("SLOW_SEGMENT_PATTERN   : %s\n", strings.Join(slowPattern, " "))
	fmt.Printf("MOTION_SEGMENT_PATTERN : %s\n", strings.Join(motionPattern, " "))
	fmt.Printf("STATS                  : %+v\n", p.Stats())
}

// sectionBudget runs a long slow sequence under a tight rolling cap and lists
// every frame that degrades because the window budget is exhausted.
func sectionBudget() {
	cfg := impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       20,
		MaxWeavesPerWindow: 2,
	}
	fmt.Println("\n==================================================================")
	fmt.Println("SECTION 2 - budget exhaustion degradation list (slow sequence)")
	fmt.Printf("CONFIG    : Order=TopFirst MotionThreshold=50 CutDelta=40 WindowFrames=%d MaxWeavesPerWindow=%d\n",
		cfg.WindowFrames, cfg.MaxWeavesPerWindow)

	const total = 12
	p := mustPlanner(cfg)
	rows := make([]row, 0, total)
	dropped := make([]int, 0)
	weaved := make([]int, 0)
	for frame := 0; frame < total; frame++ {
		submitPair(p, frame, 10, 10)
		plan, err := p.PlanFrame(frame)
		if err != nil {
			fmt.Fprintf(os.Stderr, "PlanFrame(%d): %v\n", frame, err)
			os.Exit(1)
		}
		rows = append(rows, planRow(plan, 10, 10))
		switch plan.Reason {
		case impl.ReasonBudgetExhausted:
			dropped = append(dropped, frame)
		case impl.ReasonWeave:
			weaved = append(weaved, frame)
		}
	}
	printTable("BUDGET RUN (all frames low motion 10/10)", rows)
	fmt.Printf("WEAVE_FRAMES           : %v\n", weaved)
	fmt.Printf("BUDGET_DROP_FRAMES     : %v (count=%d)\n", dropped, len(dropped))
	fmt.Printf("BUDGET_DROP_FRAMES_CSV : %s\n", joinInts(dropped))
	fmt.Printf("STATS                  : %+v\n", p.Stats())

	// Sliding-window recovery check with a shorter window so slots age out.
	slideCfg := cfg
	slideCfg.WindowFrames = 6
	slideCfg.MaxWeavesPerWindow = 2
	sp := mustPlanner(slideCfg)
	slideWeaves := make([]int, 0)
	slideDrops := make([]int, 0)
	for frame := 0; frame < 14; frame++ {
		submitPair(sp, frame, 10, 10)
		plan, err := sp.PlanFrame(frame)
		if err != nil {
			fmt.Fprintf(os.Stderr, "slide PlanFrame(%d): %v\n", frame, err)
			os.Exit(1)
		}
		if plan.Mode == impl.ModeWeave {
			slideWeaves = append(slideWeaves, frame)
		} else {
			slideDrops = append(slideDrops, frame)
		}
	}
	fmt.Printf("SLIDING_CHECK W=6 cap=2 WEAVE_FRAMES=%v DROP_FRAMES=%v\n", slideWeaves, slideDrops)
}

// sectionSnapshot checkpoints after frames 0-2 are planned, restores into a
// fresh planner and reports the next frame number plus continued budget.
func sectionSnapshot() {
	cfg := impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       10,
		MaxWeavesPerWindow: 3,
	}
	fmt.Println("\n==================================================================")
	fmt.Println("SECTION 3 - snapshot / restore cursor and budget continuity")
	fmt.Printf("CONFIG    : Order=TopFirst MotionThreshold=50 CutDelta=40 WindowFrames=%d MaxWeavesPerWindow=%d\n",
		cfg.WindowFrames, cfg.MaxWeavesPerWindow)

	p := mustPlanner(cfg)
	for frame := 0; frame < 5; frame++ {
		submitPair(p, frame, 10, 10)
	}
	for frame := 0; frame < 3; frame++ {
		if _, err := p.PlanFrame(frame); err != nil {
			fmt.Fprintf(os.Stderr, "checkpoint PlanFrame(%d): %v\n", frame, err)
			os.Exit(1)
		}
	}
	fmt.Printf("CHECKPOINT : submitted frames 0-4; planned frames 0-2 (all weave); Pending=%d Stats=%+v\n",
		p.Pending(), p.Stats())

	data, err := p.Snapshot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Snapshot: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("SNAPSHOT   : %d bytes, magic envelope version 1\n", len(data))

	restored := mustPlanner(cfg)
	if err := restored.Restore(data); err != nil {
		fmt.Fprintf(os.Stderr, "Restore: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("RESTORED   : Pending=%d Stats=%+v (must match checkpoint)\n", restored.Pending(), restored.Stats())

	// Replaying an already planned frame must return the first plan and must
	// not consume budget or increment counters.
	replay, err := restored.PlanFrame(2)
	if err != nil {
		fmt.Fprintf(os.Stderr, "replay PlanFrame(2): %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("REPLAY f=2 : mode=%s reason=%s fields=%s motion=%d; Stats after replay=%+v\n",
		modeLetter(replay.Mode), replay.Reason, fieldsString(replay.Fields), replay.Motion, restored.Stats())

	next, err := restored.PlanFrame(3)
	if err != nil {
		fmt.Fprintf(os.Stderr, "restored PlanFrame(3): %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("NEXT FRAME : PlanFrame(3) -> frame=%d mode=%s reason=%s fields=%s motion=%d\n",
		next.Frame, modeLetter(next.Mode), next.Reason, fieldsString(next.Fields), next.Motion)
	fmt.Printf("NEXT_FRAME_AFTER_RESTORE = %d\n", next.Frame)

	plan4, err := restored.PlanFrame(4)
	if err != nil {
		fmt.Fprintf(os.Stderr, "restored PlanFrame(4): %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("FOLLOWUP f=4: mode=%s reason=%s\n", modeLetter(plan4.Mode), plan4.Reason)
	fmt.Printf("FINAL STATS : %+v\n", restored.Stats())

	// Negative control: malformed payloads must be rejected with ErrBadSnapshot
	// and must not disturb the restored state.
	before := restored.Stats()
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		fmt.Fprintf(os.Stderr, "nil restore error = %v, want ErrBadSnapshot\n", err)
		os.Exit(1)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		fmt.Fprintf(os.Stderr, "garbage restore error = %v, want ErrBadSnapshot\n", err)
		os.Exit(1)
	}
	if restored.Stats() != before {
		fmt.Fprintf(os.Stderr, "stats changed after failed restore: before=%+v after=%+v\n", before, restored.Stats())
		os.Exit(1)
	}
	fmt.Println("BAD_SNAPSHOT_CONTROL: nil and garbage payloads rejected with ErrBadSnapshot; state unchanged")
}

func joinInts(values []int) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprintf("%d", value))
	}
	return strings.Join(parts, ",")
}

func main() {
	sectionSlowMotion()
	sectionBudget()
	sectionSnapshot()
	fmt.Println("\nREPORT COMPLETE")
}
