package qemu

import (
	"slices"
	"testing"
)

func TestDefaultAudioBackend(t *testing.T) {
	for host, want := range map[string]AudioBackend{
		"darwin":  AudioCoreAudio,
		"linux":   AudioPulse,
		"windows": AudioDirectSound,
	} {
		if got := DefaultAudioBackend(host); got != want {
			t.Errorf("DefaultAudioBackend(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestAudioArgs(t *testing.T) {
	tests := []struct {
		name  string
		audio Audio
		want  []string
	}{
		{
			name:  "linux guest gets output-only virtio-sound",
			audio: Audio{Backend: AudioCoreAudio},
			want: []string{
				"-audiodev", "coreaudio,id=snd0",
				"-device", "virtio-sound-pci,audiodev=snd0,streams=1",
			},
		},
		{
			name:  "windows guest gets Intel HD Audio",
			audio: Audio{Backend: AudioCoreAudio, Windows: true},
			want: []string{
				"-audiodev", "coreaudio,id=snd0",
				"-device", "ich9-intel-hda",
				"-device", "hda-output,audiodev=snd0",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.audio.Args(); !slices.Equal(got, tt.want) {
				t.Errorf("Args() = %q, want %q", got, tt.want)
			}
		})
	}
}
