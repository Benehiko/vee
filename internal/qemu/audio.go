package qemu

// AudioBackend names a QEMU -audiodev driver: the host sound API the guest's
// sound card plays through.
type AudioBackend string

const (
	// AudioCoreAudio plays through macOS Core Audio.
	AudioCoreAudio AudioBackend = "coreaudio"
	// AudioPulse plays through the PulseAudio protocol, which PipeWire also
	// serves (pipewire-pulse) on current Linux desktops.
	AudioPulse AudioBackend = "pa"
	// AudioDirectSound plays through Windows DirectSound.
	AudioDirectSound AudioBackend = "dsound"
)

// audiodevID ties the -audiodev backend to the sound device that uses it.
const audiodevID = "snd0"

// DefaultAudioBackend returns the -audiodev driver for a host OS.
func DefaultAudioBackend(hostOS string) AudioBackend {
	switch hostOS {
	case "darwin":
		return AudioCoreAudio
	case "windows":
		return AudioDirectSound
	}
	return AudioPulse
}

// Audio is a guest sound card wired to a host audio backend. It is output
// only: an input stream would open the host microphone, and on macOS that
// asks for microphone permission on the process that runs QEMU.
type Audio struct {
	Backend AudioBackend
	// Windows selects an Intel HD Audio card, which Windows drives with an
	// inbox driver. Other guests get virtio-sound, which Linux drives with
	// virtio_snd.
	Windows bool
}

// Args returns the -audiodev backend and the -device values for the card.
func (a *Audio) Args() []string {
	args := []string{"-audiodev", string(a.Backend) + ",id=" + audiodevID}
	if a.Windows {
		return append(args,
			"-device", "ich9-intel-hda",
			"-device", "hda-output,audiodev="+audiodevID)
	}
	// streams=1 leaves only the playback stream: virtio-sound numbers output
	// streams first.
	return append(args, "-device", "virtio-sound-pci,audiodev="+audiodevID+",streams=1")
}

// WithAudio attaches a guest sound card played through the host.
func WithAudio(a *Audio) QemuOptions {
	return func(q *BaseMachine) {
		q.audio = a
	}
}
