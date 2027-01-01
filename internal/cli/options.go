package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/util/validation"
)

const DefaultRequestTimeout = 10 * time.Second

// Options contains the common command line options shared by status and doctor.
type Options struct {
	Kubeconfig     string
	Context        string
	Namespace      string
	RequestTimeout time.Duration
}

func AddFlags(cmd *cobra.Command, opts *Options) {
	cmd.Flags().StringVar(&opts.Kubeconfig, "kubeconfig", opts.Kubeconfig, "Path to the kubeconfig file")
	cmd.Flags().StringVar(&opts.Context, "context", opts.Context, "Kubeconfig context to use")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", opts.Namespace, "Namespace of the HomeAssistant resource")
	cmd.Flags().DurationVar(&opts.RequestTimeout, "request-timeout", opts.RequestTimeout, "Timeout for Kubernetes API requests")
}

func NewOptions() Options {
	return Options{RequestTimeout: DefaultRequestTimeout}
}

// Validate checks a single, non-empty DNS subdomain name and a positive timeout.
func (o Options) Validate(args []string) (string, error) {
	if len(args) != 1 {
		if len(args) == 0 {
			return "", fmt.Errorf("exactly one HomeAssistant name is required; provide the name of the home")
		}
		return "", fmt.Errorf("exactly one HomeAssistant name is required, got %d arguments; select one home explicitly", len(args))
	}
	name := args[0]
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return "", fmt.Errorf("invalid HomeAssistant name %q: %s", name, errs[0])
	}
	if o.RequestTimeout <= 0 {
		return "", fmt.Errorf("request-timeout must be positive")
	}
	if o.Namespace != "" {
		if errs := validation.IsDNS1123Label(o.Namespace); len(errs) > 0 {
			return "", fmt.Errorf("invalid namespace %q: %s", o.Namespace, errs[0])
		}
	}
	return name, nil
}
