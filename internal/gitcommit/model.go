package gitcommit

import (
	"time"

	"github.com/osrbck/skillbook/internal/provider"
)

// Writing a commit plan is small work: a few subjects and which paths go together. It does not
// need the model the user is working with. `run` hands it to the smallest current model of the
// provider the user is already on (see package provider). Everything else is this program.

const systemPrompt = "You write git commit plans. Answer with one JSON object and nothing else."

type model = provider.Model

var (
	hosts      = provider.Hosts
	isHost     = provider.IsHost
	detectHost = provider.DetectHost
	findCLI    = provider.FindCLI
	listModels = provider.ListModels
	pickModel  = provider.PickSmall
)

func askModel(host, binary, model, prompt string, timeout time.Duration) (answer, why string) {
	return provider.Ask(host, binary, model, systemPrompt, prompt, timeout)
}
