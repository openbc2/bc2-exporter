// Thin libopus encoder over the ccgo-transpiled libopus 1.6.1 of github.com/kazzmir/opus-go v1.7.0
// (commit bc2aa842b45aaa82636296012c04c4782b8df7c3), BSD 3-Clause (LICENSE-opus-go; libopus licence: NOTICE).
// Adapted from that module's opus/encoder.go: the upstream Encoder hides the ctl call, and ffmpeg's libopus
// wrapper (the encoder our packs were made with) runs UNCONSTRAINED VBR, which needs OPUS_SET_VBR_CONSTRAINT(0).
package opusenc

import (
	"errors"
	"fmt"
	"unsafe"

	libc "github.com/kazzmir/opus-go/libcshim"
	"github.com/kazzmir/opus-go/opusccenc"
)

const (
	appVoIP  = int32(opusccenc.OPUS_APPLICATION_VOIP)
	appAudio = int32(opusccenc.OPUS_APPLICATION_AUDIO)
)

// encoder is one libopus encoder state; not safe for concurrent use (one per goroutine).
type encoder struct {
	tls               *libc.TLS
	st                uintptr
	pcmBuf, packetBuf cBuf
}

func newEncoder(rate, channels int, app int32) (*encoder, error) {
	tls := libc.NewTLS()
	if tls == nil {
		return nil, errors.New("opusenc: no TLS")
	}
	st, err := opusccenc.Opus_opus_encoder_create(tls, opusccenc.OpusT_opus_int32(rate), int32(channels), app)
	if err != nil || st == 0 {
		opusccenc.FreePseudostackTLS(tls)
		tls.Close()
		return nil, fmt.Errorf("opusenc: encoder_create(%d Hz, %d ch): %v", rate, channels, err)
	}
	return &encoder{tls: tls, st: st}, nil
}

func (e *encoder) close() {
	if e.tls == nil {
		return
	}
	opusccenc.Opus_opus_encoder_destroy(e.tls, e.st)
	e.pcmBuf.free(e.tls)
	e.packetBuf.free(e.tls)
	opusccenc.FreePseudostackTLS(e.tls)
	e.tls.Close()
	e.tls, e.st = nil, 0
}

func (e *encoder) setInt(request, value int32) error {
	bp := e.tls.Alloc(16)
	defer e.tls.Free(16)
	if ret := opusccenc.Opus_opus_encoder_ctl(e.tls, e.st, request, libc.VaList(bp, value)); ret != opusccenc.OPUS_OK {
		return fmt.Errorf("opusenc: ctl %d = %d: error %d", request, value, ret)
	}
	return nil
}

func (e *encoder) lookahead() (int, error) {
	bp := e.tls.Alloc(32)
	defer e.tls.Free(32)
	out := bp + 16
	*(*int32)(unsafe.Pointer(out)) = 0
	if ret := opusccenc.Opus_opus_encoder_ctl(e.tls, e.st, int32(opusccenc.OPUS_GET_LOOKAHEAD_REQUEST), libc.VaList(bp, out)); ret != opusccenc.OPUS_OK {
		return 0, fmt.Errorf("opusenc: get lookahead: error %d", ret)
	}
	return int(*(*int32)(unsafe.Pointer(out))), nil
}

// encode one frame of interleaved PCM (frameSize samples per channel) into packet; returns the packet length.
func (e *encoder) encode(pcm []int16, frameSize int, packet []byte) (int, error) {
	p := copyIn(e.tls, &e.pcmBuf, pcm)
	out := e.packetBuf.ensure(e.tls, len(packet))
	ret := opusccenc.Opus_opus_encode(e.tls, e.st, p, int32(frameSize), out, opusccenc.OpusT_opus_int32(len(packet)))
	if ret < 0 {
		return 0, fmt.Errorf("opusenc: encode: error %d", ret)
	}
	copy(packet, cSlice[byte](out, int(ret)))
	return int(ret), nil
}
