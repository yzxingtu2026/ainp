package attachment

import "bytes"

// DefaultAudioSizeBytes accommodates six minutes of 48 kHz stereo 16-bit WAV.
const DefaultAudioSizeBytes = 80 << 20

// GeneratedAudioMIME recognizes the supported audio containers, independent of file name.
func GeneratedAudioMIME(data []byte) string {
	switch {
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		return "audio/wav"
	case bytes.HasPrefix(data, []byte("ID3")) || len(data) >= 4 && data[0] == 0xff && data[1]&0xe6 == 0xe2:
		return "audio/mpeg"
	case bytes.HasPrefix(data, []byte("OggS")) && bytes.Contains(data[:min(len(data), 512)], []byte("OpusHead")):
		return "audio/ogg"
	}
	return ""
}

// IsGeneratedAudioMIME limits workflow delivery to supported audio containers.
func IsGeneratedAudioMIME(mime string) bool {
	return mime == "audio/wav" || mime == "audio/mpeg" || mime == "audio/ogg"
}
