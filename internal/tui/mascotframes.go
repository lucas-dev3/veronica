package tui

// The animation frames of the mascot: each frame is mascotBase with a small
// list of pixel overrides (mascotPatch), built here once and pre-rendered by
// newMascot. Coordinates are pixels: x is the column (0..mascotW-1), y the
// pixel row (0..2*mascotH-1).

// Points of the art the frames animate.
const (
	starX, starY = 10, 1 // core of the floating light
)

var (
	// starArms are the four arms of the light around its core.
	starArms = [4][2]int{{10, 0}, {9, 1}, {11, 1}, {10, 2}}
	// starRays lengthen the star when it is big: the left arm and the pixel
	// below it (the grid ends above and on the right).
	starRays = [2][2]int{{8, 1}, {10, 3}}
	// mascotEyes are the two eye pixels; focused eyes look one pixel right,
	// toward the light.
	mascotEyes = [2][2]int{{3, 6}, {6, 6}}
	// hairGlint is the two-pixel shine on the hair.
	hairGlint = [2][2]int{{3, 3}, {4, 3}}
	// sparkOrbit is the loop of transparent pixels around the light
	// the working sparks travel, clockwise as seen.
	sparkOrbit = [8][2]int{{9, 0}, {11, 0}, {11, 2}, {11, 3}, {9, 3}, {8, 3}, {8, 2}, {8, 0}}
)

// mascotPatches are, per set, the patches of each frame over mascotBase.
// Every set has at least one frame; frame 0 of setIdle is the base art.
var mascotPatches = [mascotSets][][]mascotPatch{
	setIdle:      idleFrames(),
	setWorking:   workingFrames(),
	setCelebrate: celebrateFrames(),
	setAlert:     alertFrames(),
}

// mascotFrames is the number of frames of set: 16 idle, 8 for the others.
func mascotFrames(set mascotSet) int { return len(mascotPatches[set]) }

// paint is a patch of every point in pts to ink.
func paint(ink byte, pts ...[2]int) []mascotPatch {
	out := make([]mascotPatch, 0, len(pts))
	for _, p := range pts {
		out = append(out, mascotPatch{p[0], p[1], ink})
	}
	return out
}

// starPatch paints the light: core, arms and, when rays != 0, the rays of
// the big star.
func starPatch(core, arms, rays byte) []mascotPatch {
	out := paint(core, [2]int{starX, starY})
	out = append(out, paint(arms, starArms[:]...)...)
	if rays != 0 {
		out = append(out, paint(rays, starRays[:]...)...)
	}
	return out
}

// sparkPatch paints ink on the points that are transparent in mascotBase, so a
// spark never covers her.
func sparkPatch(ink byte, pts ...[2]int) []mascotPatch {
	var out []mascotPatch
	for _, p := range pts {
		if p[0] >= 0 && p[0] < mascotW && p[1] >= 0 && p[1] < 2*mascotH && mascotBase[p[1]][p[0]] == mascotClear {
			out = append(out, mascotPatch{p[0], p[1], ink})
		}
	}
	return out
}

// joinPatches concatenates patch lists; later patches win.
func joinPatches(ps ...[]mascotPatch) []mascotPatch {
	var out []mascotPatch
	for _, p := range ps {
		out = append(out, p...)
	}
	return out
}

// breathPatch opens the hair by a pixel: the inhale of the idle loop.
func breathPatch() []mascotPatch {
	return []mascotPatch{{0, 8, 'H'}, {0, 11, 'H'}}
}

// focusedEyes look toward the light.
func focusedEyes() []mascotPatch {
	return joinPatches(paint('S', mascotEyes[:]...), paint('E', [2]int{4, 6}, [2]int{7, 6}))
}

// idleFrames is a 4 s loop at 250 ms: breathing (frames 4-7 and 12-15), the
// light twinkling (white core every 4 frames, a full sparkle at 10),
// the hair glinting (8-9) and one blink (11).
func idleFrames() [][]mascotPatch {
	twinkle := paint('w', [2]int{starX, starY})
	return [][]mascotPatch{
		0:  nil,
		1:  nil,
		2:  twinkle,
		3:  nil,
		4:  breathPatch(),
		5:  breathPatch(),
		6:  joinPatches(breathPatch(), twinkle),
		7:  breathPatch(),
		8:  paint('w', hairGlint[:]...),
		9:  paint('w', hairGlint[:]...),
		10: joinPatches(starPatch('w', 'c', 0), sparkPatch('z', [2]int{9, 0}, [2]int{11, 2})),
		11: paint('S', mascotEyes[:]...),
		12: breathPatch(),
		13: breathPatch(),
		14: joinPatches(breathPatch(), twinkle),
		15: breathPatch(),
	}
}

// workingFrames is a 1 s loop at 125 ms: the light pulses from small
// to big and back while four sparks (gold and cyan) circle it; the eyes
// look at the light.
func workingFrames() [][]mascotPatch {
	pulse := [4][]mascotPatch{
		starPatch('w', 'C', 0),
		starPatch('w', 'c', 0),
		starPatch('w', 'c', 'C'),
		starPatch('w', 'w', 'c'),
	}
	levels := [8]int{0, 1, 2, 3, 3, 2, 1, 0}
	out := make([][]mascotPatch, 8)
	for k := range out {
		var sp []mascotPatch
		for j := 0; j < 4; j++ {
			ink := byte('g')
			if j%2 == 1 {
				ink = 'z'
			}
			sp = append(sp, sparkPatch(ink, sparkOrbit[(k+2*j)%len(sparkOrbit)])...)
		}
		out[k] = joinPatches(focusedEyes(), pulse[levels[k]], sp)
	}
	return out
}

// celebrateFrames are played twice (2 s at 125 ms): she raises her
// hand higher, the light flashes white and rings of sparks burst out of it,
// gold in the first half and cyan in the second.
func celebrateFrames() [][]mascotPatch {
	arm := []mascotPatch{{10, 5, 'S'}, {10, 7, 'J'}, {10, 9, mascotClear}}
	out := make([][]mascotPatch, 8)
	for k := range out {
		flash := starPatch('w', 'c', 0)
		if k%2 == 0 {
			flash = starPatch('w', 'w', 'w')
		}
		ink := byte('g')
		if k >= 4 {
			ink = 'z'
		}
		r := k%4 + 1
		var ring [][2]int
		for _, d := range [8][2]int{{-1, -1}, {0, -1}, {1, -1}, {-1, 0}, {1, 0}, {-1, 1}, {0, 1}, {1, 1}} {
			ring = append(ring, [2]int{starX + d[0]*r, starY + d[1]*r})
		}
		out[k] = joinPatches(arm, flash, sparkPatch(ink, ring...))
	}
	return out
}

// alertFrames are played twice (2 s at 125 ms): the light turns red
// and blinks, big and small, dark in between.
func alertFrames() [][]mascotPatch {
	big, small := starPatch('X', 'X', 'X'), starPatch('X', 'q', 0)
	off := starPatch(mascotClear, mascotClear, 0)
	return [][]mascotPatch{big, off, small, off, big, off, small, off}
}
