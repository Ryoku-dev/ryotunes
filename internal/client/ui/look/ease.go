package look

// hoverSpring and pressSpring are the frequencies of the Material 3 standard
// springs behind the app's pointer feedback (M3's default spring stiffness
// 1500 is a natural frequency of about 38): hover settles in roughly 300 ms,
// press in under 200, and reversals carry momentum the way a spring should.
const (
	hoverSpring = 38
	pressSpring = 47
)
