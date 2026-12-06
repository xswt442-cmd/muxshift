// Package align estimates the time offset between two recordings of the same
// event from their content alone.
//
// It compares log-energy envelopes rather than samples: level, codec and mixing
// differences are common between two recordings of one event, while the shape
// of the energy over time is not. Nothing here uses network arrival time, player
// position or wall clock, because none of those are event time.
//
// A result is only a suggestion. The package never writes a timeline and never
// moves a player; callers decide whether an accepted offset is worth showing.
package align

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

// DefaultHop is the envelope resolution. Ten milliseconds is small enough to
// put two recordings on the same frame and large enough to keep the search
// cheap for a minute of audio.
const DefaultHop = 10 * time.Millisecond

// Envelope is a log-energy series sampled every Hop.
type Envelope struct {
	Hop    time.Duration
	Values []float64
}

// Duration is how much audio the envelope covers.
func (e Envelope) Duration() time.Duration {
	return time.Duration(len(e.Values)) * e.Hop
}

// FromFloat32 turns mono float samples in [-1, 1] into a log-energy envelope.
// Samples outside the range are clamped so a decoded stream with a bad peak
// cannot dominate the envelope.
func FromFloat32(samples []float32, rate int, hop time.Duration) (Envelope, error) {
	if rate <= 0 {
		return Envelope{}, fmt.Errorf("%w: sample rate %d", core.ErrInvalid, rate)
	}
	if hop <= 0 {
		return Envelope{}, fmt.Errorf("%w: envelope hop %s", core.ErrInvalid, hop)
	}
	high, low := bits.Mul64(uint64(rate), uint64(hop))
	if high >= uint64(time.Second) {
		return Envelope{}, fmt.Errorf("%w: samples per envelope frame", core.ErrTimeRange)
	}
	samplesPerFrame, _ := bits.Div64(high, low, uint64(time.Second))
	if samplesPerFrame > uint64(len(samples)) {
		return Envelope{}, fmt.Errorf("%w: %d samples are shorter than one %s frame", core.ErrInvalid, len(samples), hop)
	}
	perFrame := int(samplesPerFrame)
	if perFrame < 1 {
		return Envelope{}, fmt.Errorf("%w: hop %s is shorter than one sample at %d Hz", core.ErrInvalid, hop, rate)
	}
	values := make([]float64, 0, len(samples)/perFrame)
	for start := 0; start <= len(samples)-perFrame; start += perFrame {
		var energy float64
		for _, sample := range samples[start : start+perFrame] {
			if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
				sample = 0
			} else if sample > 1 {
				sample = 1
			} else if sample < -1 {
				sample = -1
			}
			energy += float64(sample) * float64(sample)
		}
		values = append(values, math.Log1p(math.Sqrt(energy/float64(perFrame))*20))
	}
	return Envelope{Hop: hop, Values: values}, nil
}

// FromInt16 is FromFloat32 for signed 16-bit PCM, which is what ffmpeg writes
// with "-f s16le".
func FromInt16(samples []int16, rate int, hop time.Duration) (Envelope, error) {
	converted := make([]float32, len(samples))
	for index, sample := range samples {
		converted[index] = float32(sample) / 32768
	}
	return FromFloat32(converted, rate, hop)
}

// Limits decide when an offset is reported as accepted.
type Limits struct {
	// MaxLag bounds the search. A candidate at the edge is reported as
	// unconfirmed because the true offset may lie outside the window.
	MaxLag time.Duration
	// MinPeak is the lowest correlation that counts as shared content.
	MinPeak float64
	// MinConfidence is how far the best candidate must stand above the
	// runner-up, as a fraction of the peak.
	MinConfidence float64
	// MinOverlap is the shortest span the two windows must still share at the
	// chosen offset. Two windows of different lengths are compared over the part
	// they share, so this is what a proposal may rest on.
	MinOverlap time.Duration
}

// DefaultLimits are the values the offline probe uses.
func DefaultLimits() Limits {
	return Limits{MaxLag: 60 * time.Second, MinPeak: 0.25, MinConfidence: 0.5, MinOverlap: 10 * time.Second}
}

func (l Limits) withDefaults() Limits {
	if l.MaxLag <= 0 {
		l.MaxLag = DefaultLimits().MaxLag
	}
	if l.MinPeak <= 0 {
		l.MinPeak = DefaultLimits().MinPeak
	}
	if l.MinConfidence <= 0 {
		l.MinConfidence = DefaultLimits().MinConfidence
	}
	if l.MinOverlap <= 0 {
		l.MinOverlap = DefaultLimits().MinOverlap
	}
	return l
}

// Result is one comparison. Accepted means the evidence supports the offset;
// every field is filled even when it does not, so a caller can show why.
type Result struct {
	Offset   time.Duration
	Peak     float64
	RunnerUp float64
	// RunnerOffset is where the second candidate sits, for diagnostics.
	RunnerOffset time.Duration
	Confidence   float64
	// Overlap is how much audio the two windows share at Offset.
	Overlap  time.Duration
	Accepted bool
	Reason   string
}

// Compare correlates two envelopes and reports the best offset. The returned
// offset follows the timeline convention targetMediaTime = sharedEventTime +
// offset: a positive offset means b's content runs later than a's, so b has to
// be moved forward to line up.
func Compare(a, b Envelope, limits Limits) (Result, error) {
	limits = limits.withDefaults()
	if a.Hop <= 0 || b.Hop <= 0 {
		return Result{}, fmt.Errorf("%w: envelope hops must be positive", core.ErrInvalid)
	}
	if a.Hop != b.Hop {
		return Result{}, fmt.Errorf("%w: envelopes use %s and %s hops", core.ErrInvalid, a.Hop, b.Hop)
	}
	if len(a.Values) < 8 || len(b.Values) < 8 {
		return Result{}, fmt.Errorf("%w: %d and %d envelope frames are too few to compare", core.ErrInvalid, len(a.Values), len(b.Values))
	}

	best := -math.MaxFloat64
	bestLag := 0
	bestOverlap := 0
	shortest := len(a.Values)
	if len(b.Values) < shortest {
		shortest = len(b.Values)
	}
	longest := len(a.Values)
	if len(b.Values) > longest {
		longest = len(b.Values)
	}
	if time.Duration(longest) > time.Duration(math.MaxInt64)/a.Hop {
		return Result{}, fmt.Errorf("%w: envelope duration", core.ErrTimeRange)
	}
	maxLag := longest - 1
	if requested := limits.MaxLag / a.Hop; requested < time.Duration(maxLag) {
		maxLag = int(requested)
	}
	// A candidate that shares only a handful of frames proves nothing: two
	// unrelated envelopes will agree by chance over eight frames. Require a
	// quarter of the shorter window to overlap.
	minOverlap := shortest / 4
	if minOverlap < 8 {
		minOverlap = 8
	}
	scores := make([]float64, 0, 2*maxLag+1)
	lags := make([]int, 0, 2*maxLag+1)

	for lag := -maxLag; lag <= maxLag; lag++ {
		score, overlap, ok := correlation(a.Values, b.Values, lag)
		if !ok || overlap < minOverlap {
			continue
		}
		scores = append(scores, score)
		lags = append(lags, lag)
		if score > best {
			best, bestLag, bestOverlap = score, lag, overlap
		}
	}
	if best == -math.MaxFloat64 {
		return Result{}, fmt.Errorf("%w: no lag produced an overlap of %d frames", ErrNoSuggestion, minOverlap)
	}

	// Lags close to the best one describe the same match: a speech envelope
	// stays similar over tens of milliseconds, so a candidate 30 ms away is the
	// same peak seen slightly off, not a rival explanation.
	neighbourRadius := int(500 * time.Millisecond / a.Hop)
	if neighbourRadius < 2 {
		neighbourRadius = 2
	}
	runnerUp := -math.MaxFloat64
	runnerLag := 0
	hasRunnerUp := false
	for index, score := range scores {
		if abs(lags[index]-bestLag) <= neighbourRadius {
			continue
		}
		if score > runnerUp {
			runnerUp = score
			runnerLag = lags[index]
		}
		hasRunnerUp = true
	}
	if !hasRunnerUp {
		runnerUp = 0
	}
	confidence := 0.0
	if hasRunnerUp && best > 0 {
		confidence = 1 - runnerUp/best
	}
	// The overlap is the part of the two windows that actually takes part in the
	// comparison at the chosen lag: with windows of different lengths it is the
	// shorter one, and a large lag removes that many frames from the end.
	result := Result{
		Offset:       time.Duration(bestLag) * a.Hop,
		Peak:         best,
		RunnerUp:     runnerUp,
		RunnerOffset: time.Duration(runnerLag) * a.Hop,
		Confidence:   confidence,
		Overlap:      time.Duration(bestOverlap) * a.Hop,
		Accepted:     true,
	}
	switch {
	case best <= 0:
		result.Accepted = false
		result.Reason = fmt.Sprintf("the best peak is %.3f, so it does not describe shared content", best)
	case best < limits.MinPeak:
		result.Accepted = false
		result.Reason = fmt.Sprintf("the best peak is %.3f, below %.2f: no shared content", best, limits.MinPeak)
	case abs(bestLag) == maxLag:
		result.Accepted = false
		result.Reason = fmt.Sprintf("the candidate sits at the edge of the %s search window", limits.MaxLag)
	case !hasRunnerUp:
		result.Accepted = false
		result.Reason = "no independent runner-up validates the best candidate"
	case confidence < limits.MinConfidence:
		result.Accepted = false
		result.Reason = fmt.Sprintf("the next candidate is only %.3f below the peak, so the match is ambiguous", best-runnerUp)
	case result.Overlap < limits.MinOverlap:
		result.Accepted = false
		result.Reason = fmt.Sprintf("only %s of the windows overlap at this offset, below %s",
			result.Overlap.Round(10*time.Millisecond), limits.MinOverlap)
	default:
		result.Reason = "a single candidate stands out"
	}
	return result, nil
}

// correlation sums the products of two normalised envelopes at one integer lag.
// Both series are normalised before the sum so that a level difference does not
// change the score.
func correlation(a, b []float64, lag int) (float64, int, bool) {
	startA, startB := 0, 0
	if lag > 0 {
		startB = lag
	} else if lag < 0 {
		startA = -lag
	}
	if startA >= len(a) || startB >= len(b) {
		return 0, 0, false
	}
	overlap := len(a) - startA
	if available := len(b) - startB; available < overlap {
		overlap = available
	}
	if overlap <= 0 {
		return 0, 0, false
	}
	return normalisedDot(a[startA:startA+overlap], b[startB:startB+overlap])
}

func normalisedDot(a, b []float64) (float64, int, bool) {
	count := len(a)
	if len(b) < count {
		count = len(b)
	}
	if count == 0 {
		return 0, 0, false
	}
	// Subtract the mean first: the envelopes of two different recordings often
	// sit at a similar level, and a plain dot product would report that shared
	// level as a match at every lag.
	var meanA, meanB float64
	for index := 0; index < count; index++ {
		if !isFinite(a[index]) || !isFinite(b[index]) {
			return 0, 0, false
		}
		meanA += a[index]
		meanB += b[index]
	}
	meanA /= float64(count)
	meanB /= float64(count)
	if !isFinite(meanA) || !isFinite(meanB) {
		return 0, 0, false
	}
	var dot, sumA, sumB float64
	for index := 0; index < count; index++ {
		left := a[index] - meanA
		right := b[index] - meanB
		dot += left * right
		sumA += left * left
		sumB += right * right
	}
	if !isFinite(dot) || !isFinite(sumA) || !isFinite(sumB) {
		return 0, 0, false
	}
	if sumA <= 0 || sumB <= 0 {
		return 0, count, false
	}
	score := dot / math.Sqrt(sumA*sumB)
	if !isFinite(score) {
		return 0, 0, false
	}
	return score, count, true
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// ErrNoSuggestion marks a comparison that could not produce a candidate at all,
// as opposed to one that produced candidates and refused them.
var ErrNoSuggestion = errors.New("no candidate offset could be computed")
