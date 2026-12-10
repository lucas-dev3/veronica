package voice

import (
	"encoding/binary"
	"math"
	"slices"
	"sync"
)

// The splitter cuts the audio of a recording (16 kHz mono, 16 bits little
// endian) into phrases at the pauses, so that each can be transcribed while
// the speaker goes on. Audio without speech is dropped, which also keeps
// whisper from making words up out of silence.

const (
	rate       = 16000
	frameBytes = rate / 50 * 2 // 20 ms

	// Times in frames of 20 ms.
	longPause  = 100  // 2 s of silence ends a phrase
	shortPause = 40   // 0.8 s ends it once it is long enough
	longEnough = 200  // 4 s: shorter pieces are not worth a transcription
	maxPhrase  = 1000 // 20 s: whisper reads 30 s at a time
	leadIn     = 15   // 0.3 s kept from before the speech
	minSpeech  = 8    // 0.16 s: less than this is a click
	draftStep  = 25   // 0.5 s of new speech is worth a new draft

	// A frame is speech when its level passes noiseFactor times the quietest
	// of the last noiseSpan frames, within these bounds.
	minLevel    = 200.0
	maxLevel    = 1500.0
	noiseFactor = 3.0
	noiseSpan   = 150 // 3 s
)

// splitter is an io.Writer of audio that calls emit with each phrase.
type splitter struct {
	emit  func(pcm []byte)
	total int // bytes written

	mu      sync.Mutex // Write and end against draft
	drafted int        // voiced when the last draft was taken

	rest   []byte    // less than a frame
	phrase []byte    // the current one
	voiced int       // frames of speech in it
	silent int       // frames of silence at its end
	levels []float64 // of the last noiseSpan frames
}

func (s *splitter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total += len(p)
	s.rest = append(s.rest, p...)
	for len(s.rest) >= frameBytes {
		s.frame(s.rest[:frameBytes])
		s.rest = s.rest[frameBytes:]
	}
	return len(p), nil
}

func (s *splitter) frame(f []byte) {
	level := rms(f)
	s.levels = append(s.levels, level)
	if len(s.levels) > noiseSpan {
		s.levels = s.levels[1:]
	}
	speech := level > min(maxLevel, max(minLevel, noiseFactor*slices.Min(s.levels)))
	s.phrase = append(s.phrase, f...)
	if speech {
		s.voiced++
		s.silent = 0
	} else {
		s.silent++
	}
	if s.voiced == 0 {
		// Nothing said yet: keep only the lead in.
		if n := len(s.phrase) - leadIn*frameBytes; n > 0 {
			s.phrase = s.phrase[n:]
		}
		return
	}
	frames := len(s.phrase) / frameBytes
	if s.silent >= longPause || s.silent >= shortPause && frames-s.silent >= longEnough || frames >= maxPhrase {
		s.flush()
	}
}

// flush ends the current phrase, emitting it when it has speech.
func (s *splitter) flush() {
	if s.voiced >= minSpeech {
		// Most of the closing silence is of no use.
		end := len(s.phrase) - max(0, s.silent-leadIn)*frameBytes
		s.emit(slices.Clone(s.phrase[:end]))
	}
	s.phrase, s.voiced, s.silent, s.drafted = nil, 0, 0, 0
}

// end flushes what is left once nothing else is written.
func (s *splitter) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flush()
}

// draft is a copy of the phrase being said, when it has enough speech that
// the last draft did not. Not while waiting reports a finished phrase not
// yet taken: its text comes first.
func (s *splitter) draft(waiting func() bool) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if waiting() || s.voiced-s.drafted < draftStep {
		return nil, false
	}
	s.drafted = s.voiced
	return slices.Clone(s.phrase), true
}

// rms is the level of a frame.
func rms(f []byte) float64 {
	var sum float64
	for i := 0; i+1 < len(f); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(f[i:])))
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(f)/2))
}

// wav puts the header of a WAV file before the audio.
func wav(pcm []byte) []byte {
	le := binary.LittleEndian
	h := make([]byte, 44, 44+len(pcm))
	copy(h, "RIFF")
	le.PutUint32(h[4:], uint32(36+len(pcm)))
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)     // size of the format block
	le.PutUint16(h[20:], 1)      // PCM
	le.PutUint16(h[22:], 1)      // mono
	le.PutUint32(h[24:], rate)   // samples per second
	le.PutUint32(h[28:], rate*2) // bytes per second
	le.PutUint16(h[32:], 2)      // bytes per sample
	le.PutUint16(h[34:], 16)     // bits per sample
	copy(h[36:], "data")
	le.PutUint32(h[40:], uint32(len(pcm)))
	return append(h, pcm...)
}
