package look

// The Hub's working curve is OutCubic (anim.EaseOutCubic) and its pointer
// follow is anim.Chase; the library has both. Only the overshooting curve the
// Hub keeps for its chevrons and outline nodes is the app's.

// hoverSpring and pressSpring are the frequencies of the Material 3 standard
// springs behind the app's pointer feedback (M3's default spring stiffness
// 1500 is a natural frequency of about 38): hover settles in roughly 300 ms,
// press in under 200, and reversals carry momentum the way a spring should.
const (
	hoverSpring = 38
	pressSpring = 47
)

// EaseOutBackChevron is Qt's Easing.OutBack with overshoot 1.6, the Hub's
// folder chevron turn.
func EaseOutBackChevron(t float32) float32 { return easeOutBack(t, 1.6) }

// EaseOutBackNode is Qt's Easing.OutBack with overshoot 2, the Hub's outline
// node growing as its section is read.
func EaseOutBackNode(t float32) float32 { return easeOutBack(t, 2) }

// easeOutBack is Qt's OutBack: it passes the target by an amount set by s and
// settles back on it, landing exactly at 1.
func easeOutBack(t, s float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	t--
	return t*t*((s+1)*t+s) + 1
}

// cubicBezier solves a Material 3 easing: it finds the parameter whose x
// equals the progress and returns that parameter's y, landing exactly on 0
// and 1 at the ends. The library's chisel is the same solver on the
// emphasized curve (.2, 0, 0, 1); these are its two one-sided members.
func cubicBezier(x1, y1, x2, y2 float32) func(float32) float32 {
	axis := func(v, first, second float32) float32 {
		inverse := 1 - v
		return 3*inverse*inverse*v*first + 3*inverse*v*v*second + v*v*v
	}
	return func(progress float32) float32 {
		if progress <= 0 {
			return 0
		}
		if progress >= 1 {
			return 1
		}
		low, high := float32(0), float32(1)
		for range 24 {
			middle := (low + high) / 2
			if axis(middle, x1, x2) < progress {
				low = middle
			} else {
				high = middle
			}
		}
		return axis((low+high)/2, y1, y2)
	}
}

// The Material 3 emphasized family (hamen/material-3-skill): Lithic's chisel
// is Emphasized itself, cubic-bezier(.2, 0, 0, 1). What leaves the screen
// accelerates out and is gone early; what arrives decelerates and settles.
var (
	EaseEmphasizedDecelerate = cubicBezier(.05, .7, .1, 1)
	EaseEmphasizedAccelerate = cubicBezier(.3, 0, .8, .15)
)
