package opusenc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/kazzmir/opus-go/ogg"
	"github.com/kazzmir/opus-go/player"
	"github.com/kazzmir/opus-go/resample"
)

// Vendor is the OpusTags vendor string of every file we write (no comments, no timestamps).
const Vendor = "bc2export libopus 1.6.1"

// Options mirror what scripts/lib/opus.js passed to ffmpeg: `-c:a libopus -b:a <Bitrate> -application <Application>`
// (ffmpeg defaults kept: VBR on and unconstrained, complexity 10, 20 ms frames).
type Options struct {
	Bitrate     int    // bits per second; 0 = 96000 (the builders' default "96k")
	Application string // "audio" (default) or "voip"
}

// PCM is decoded 16-bit interleaved audio.
type PCM struct {
	Rate, Channels int
	Samples        []int16
}

// ParseWAV reads a RIFF WAVE of 16-bit PCM (mono or stereo); other chunks are skipped.
func ParseWAV(d []byte) (*PCM, error) {
	if len(d) < 12 || string(d[0:4]) != "RIFF" || string(d[8:12]) != "WAVE" {
		return nil, errors.New("opusenc: not a RIFF WAVE")
	}
	var p PCM
	bits, format := 0, 0
	for pos := 12; pos+8 <= len(d); {
		id, size := string(d[pos:pos+4]), int(binary.LittleEndian.Uint32(d[pos+4:]))
		body := d[pos+8:]
		if size < len(body) {
			body = body[:size]
		}
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, errors.New("opusenc: short fmt chunk")
			}
			format = int(binary.LittleEndian.Uint16(body[0:]))
			p.Channels = int(binary.LittleEndian.Uint16(body[2:]))
			p.Rate = int(binary.LittleEndian.Uint32(body[4:]))
			bits = int(binary.LittleEndian.Uint16(body[14:]))
		case "data":
			if format != 1 || bits != 16 {
				return nil, fmt.Errorf("opusenc: WAV format %d / %d bits (want PCM 16)", format, bits)
			}
			if p.Channels != 1 && p.Channels != 2 {
				return nil, fmt.Errorf("opusenc: %d channels (want 1 or 2)", p.Channels)
			}
			n := len(body) / 2
			n -= n % p.Channels
			p.Samples = make([]int16, n)
			for i := range p.Samples {
				p.Samples[i] = int16(binary.LittleEndian.Uint16(body[2*i:]))
			}
			return &p, nil
		}
		pos += 8 + size + size&1
	}
	return nil, errors.New("opusenc: no data chunk")
}

func nativeRate(r int) bool {
	switch r {
	case 8000, 12000, 16000, 24000, 48000:
		return true
	}
	return false
}

// EncodeWAV encodes a 16-bit PCM WAV to Ogg Opus. Deterministic: serial 0, fixed tags.
// Rates libopus takes natively (8/12/16/24/48 kHz) are encoded as they are; any other rate is resampled to 48 kHz first
// (ffmpeg did the same with its own resampler, so those files match the old packs less closely).
func EncodeWAV(wav []byte, opt Options) ([]byte, error) {
	p, err := ParseWAV(wav)
	if err != nil {
		return nil, err
	}
	return Encode(p, opt)
}

// Encode encodes interleaved PCM to Ogg Opus (see EncodeWAV).
func Encode(p *PCM, opt Options) ([]byte, error) {
	bitrate := opt.Bitrate
	if bitrate == 0 {
		bitrate = 96000
	}
	app := appAudio
	switch opt.Application {
	case "", "audio":
	case "voip":
		app = appVoIP
	default:
		return nil, fmt.Errorf("opusenc: application %q", opt.Application)
	}
	ch, samples, encRate := p.Channels, p.Samples, p.Rate
	if !nativeRate(encRate) {
		samples = resample.Int16(samples, ch, encRate, ogg.OpusSampleRateHz)
		encRate = ogg.OpusSampleRateHz
	}
	scale := ogg.OpusSampleRateHz / encRate // granules and pre-skip count 48 kHz samples (RFC 7845)

	e, err := newEncoder(encRate, ch, app)
	if err != nil {
		return nil, err
	}
	defer e.close()
	for _, c := range [][2]int32{
		{int32(opusccenc_SET_BITRATE), int32(bitrate)},
		{int32(opusccenc_SET_VBR), 1},
		{int32(opusccenc_SET_VBR_CONSTRAINT), 0},
		{int32(opusccenc_SET_COMPLEXITY), 10},
	} {
		if err := e.setInt(c[0], c[1]); err != nil {
			return nil, err
		}
	}
	lookahead, err := e.lookahead()
	if err != nil {
		return nil, err
	}
	preSkip := lookahead * scale

	var out bytes.Buffer
	pw := ogg.NewPageWriter(&out, 0)
	head, err := ogg.BuildOpusHeadPacket(ogg.OpusHead{Version: 1, Channels: uint8(ch), PreSkip: uint16(preSkip), InputSampleRate: uint32(p.Rate)})
	if err != nil {
		return nil, err
	}
	tags, err := ogg.BuildOpusTagsPacket(ogg.OpusTags{Vendor: Vendor})
	if err != nil {
		return nil, err
	}
	if err := pw.WriteHeaderPacket(head, true); err != nil {
		return nil, err
	}
	if err := pw.WriteHeaderPacket(tags, false); err != nil {
		return nil, err
	}

	// The output lags the input by `lookahead` samples: after the input runs out, silence is fed until the last real
	// sample went through. Each packet is held one step so the final one carries EOS and the end-trimming granule.
	frame := encRate / 50
	real := len(samples) / ch
	pcm := make([]int16, frame*ch)
	packet := make([]byte, 4000)
	var held []byte
	var heldGranule uint64
	for fed := 0; fed < real+lookahead || fed == 0; fed += frame {
		lo := min(fed*ch, len(samples))
		n := copy(pcm, samples[lo:])
		clear(pcm[n:])
		nb, err := e.encode(pcm, frame, packet)
		if err != nil {
			return nil, err
		}
		if held != nil {
			if err := pw.WritePacket(held, heldGranule, false); err != nil {
				return nil, err
			}
		}
		held = append(held[:0], packet[:nb]...)
		heldGranule = uint64((fed + frame) * scale)
	}
	if err := pw.WritePacket(held, uint64(preSkip+real*scale), true); err != nil {
		return nil, err
	}
	if err := pw.Flush(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Decode returns the 48 kHz PCM of an Ogg Opus file (pre-skip and end trimming applied).
func Decode(b []byte) (*PCM, error) {
	pl, err := player.NewPlayerFromReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(pl)
	if err != nil {
		return nil, err
	}
	// the player always returns stereo; a mono stream comes back with each sample doubled
	ch, step := 2, 2
	if len(b) >= 38 && b[37] == 1 { // OpusHead channel count (first page: 27-byte header + 1 lacing byte + "OpusHead" + version)
		ch, step = 1, 4
	}
	s := make([]int16, len(raw)/step)
	for i := range s {
		s[i] = int16(binary.LittleEndian.Uint16(raw[step*i:]))
	}
	return &PCM{Rate: ogg.OpusSampleRateHz, Channels: ch, Samples: s}, nil
}
