package containerrun

import "strings"

// CDIHint returns a Config.ErrorHint for a container of what ("ACE
// Music") that uses an NVIDIA GPU. It explains an engine error about a CDI
// device: the GPU is given to the container by its CDI name, which needs
// the NVIDIA Container Toolkit's CDI file on the engine's host.
func CDIHint(what string) func(error) string {
	return func(err error) string {
		if err == nil {
			return ""
		}
		// A failure of the toolkit's hook, nvidia-cdi-hook, is something
		// else: the engine did find the device.
		if !strings.Contains(strings.ReplaceAll(strings.ToLower(err.Error()), "nvidia-cdi-hook", ""), "cdi") {
			return ""
		}
		if strings.Contains(err.Error(), `device driver "cdi"`) {
			return "Docker has CDI devices turned off, which is the default before Docker 28.3: run sudo nvidia-ctk runtime configure --runtime=docker --cdi.enabled, " +
				"restart Docker, and start the " + what + " instance again"
		}
		return "the container engine has no CDI file for the NVIDIA GPUs: install the NVIDIA Container Toolkit, " +
			"run sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml on the engine's host, and start the " + what + " instance again"
	}
}
