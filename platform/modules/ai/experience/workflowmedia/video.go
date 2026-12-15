package workflowmedia

import (
	"bytes"

	mp4 "github.com/abema/go-mp4"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// Inspect track headers and timing runs without expanding samples or decoding
// frames. Missing/incomplete tables must not turn into zero fps or "no audio".
func videoTracks(data []byte) workflow.VideoProperties {
	var props workflow.VideoProperties
	r := bytes.NewReader(data)
	tracks, err := mp4.ExtractBox(r, nil, mp4.BoxPath{mp4.BoxTypeMoov(), mp4.BoxTypeTrak()})
	if err != nil || len(tracks) == 0 {
		return props
	}
	audio, video, complete := false, false, true
	for _, track := range tracks {
		handlers, err := mp4.ExtractBoxWithPayload(r, track, mp4.BoxPath{mp4.BoxTypeMdia(), mp4.BoxTypeHdlr()})
		if err != nil || len(handlers) != 1 {
			complete = false
			continue
		}
		h := handlers[0].Payload.(*mp4.Hdlr)
		switch string(h.HandlerType[:]) {
		case "soun":
			audio = true
		case "vide":
			if !video {
				props.FPS = averageFPS(r, track)
			}
			video = true
		}
	}
	if audio || video && complete {
		props.HasAudio = &audio
	}
	return props
}

func averageFPS(r *bytes.Reader, track *mp4.BoxInfo) *float64 {
	boxes, err := mp4.ExtractBoxesWithPayload(r, track, []mp4.BoxPath{
		{mp4.BoxTypeMdia(), mp4.BoxTypeMdhd()},
		{mp4.BoxTypeMdia(), mp4.BoxTypeMinf(), mp4.BoxTypeStbl(), mp4.BoxTypeStts()},
	})
	if err != nil {
		return nil
	}
	var scale, samples, ticks float64
	for _, box := range boxes {
		switch b := box.Payload.(type) {
		case *mp4.Mdhd:
			scale = float64(b.Timescale)
		case *mp4.Stts:
			for _, entry := range b.Entries {
				if entry.SampleDelta == 0 {
					return nil
				}
				samples += float64(entry.SampleCount)
				ticks += float64(entry.SampleCount) * float64(entry.SampleDelta)
			}
		}
	}
	if scale == 0 || ticks == 0 {
		return nil
	}
	fps := scale * samples / ticks
	return &fps
}
