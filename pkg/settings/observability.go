package settings

// LoggerOutput selects where structured log records are written.
type LoggerOutput string

const (
	LoggerOutputStdout LoggerOutput = "stdout"
	LoggerOutputOTLP   LoggerOutput = "otlp"
)

// Logger is the configuration for the logger.
type Logger struct {
	Environment        Env          `mapstructure:"environment"`
	Level              string       `mapstructure:"log_level"`
	Service            string       `mapstructure:"service"`
	ServiceNamespace   string       `mapstructure:"service_namespace"`
	ProcessRole        string       `mapstructure:"process_role"`
	Version            string       `mapstructure:"version"`
	Output             LoggerOutput `mapstructure:"output"`
	OTLPEndpoint       string       `mapstructure:"otlp_endpoint"`
	Filename           string       `mapstructure:"file_log_name"`
	MaxSize            int          `mapstructure:"max_size"`
	MaxBackups         int          `mapstructure:"max_backups"`
	MaxAge             int          `mapstructure:"max_age"`
	Compress           bool         `mapstructure:"compress"`
	SamplingInitial    int          `mapstructure:"sampling_initial"`
	SamplingThereafter int          `mapstructure:"sampling_thereafter"`
	DisableSampling    bool         `mapstructure:"disable_sampling"`
}
