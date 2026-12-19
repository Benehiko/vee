package vm

const qosBoostEnvVar = "VEE_QOS_BOOST"

func SetQoSBoost(on bool) ConfigChange {
	return func(cfg *VMConfig) error {
		cfg.NoQoSBoost = !on
		return nil
	}
}

func qosBoostEnv(cfg *VMConfig) []string {
	if !cfg.NoQoSBoost {
		return nil
	}
	return []string{qosBoostEnvVar + "=0"}
}
