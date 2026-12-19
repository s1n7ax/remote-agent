package pi

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// ImageModels asks pi's built-in model catalog (`pi --list-models`) which
// models can look at images, on either platform, as the app's model values
// (domain.PiModel). dir is an empty, writable directory used as pi's home
// and agent dir; wrap, when set, runs pi in a sandbox. The catalog is
// offline, so the sandbox may (and should) have no network. pi lists a
// provider's models only when it has a key for it, so each gets a
// placeholder one.
func (r Runner) ImageModels(ctx context.Context, dir string, wrap func(argv, env []string) ([]string, []string)) (map[string]bool, error) {
	bin := r.Bin
	if bin == "" {
		bin = "pi"
	}
	argv := []string{bin, "--list-models"}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "PI_CODING_AGENT_DIR=" + dir}
	for _, provider := range providers {
		env = append(env, strings.ToUpper(strings.ReplaceAll(provider, "-", "_"))+"_API_KEY=unused")
	}
	if wrap != nil {
		argv, env = wrap(argv, env)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("pi --list-models: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return ParseImageModels(out), nil
}

// ParseImageModels reads `pi --list-models` output: a header row naming the
// columns (provider, model, …, images) and one whitespace-separated row per
// model. It returns the models of the app's platforms whose images column
// is "yes", as model values: an OpenRouter id as it is, an openai model as
// "chatgpt/<id>". pi marks moving aliases with a leading "~"; they are
// stored without it, the way model ids are passed to --model.
func ParseImageModels(out []byte) map[string]bool {
	prefix := map[string]string{}
	for platform, provider := range providers {
		prefix[provider] = ""
		if platform == domain.PlatformChatGPT {
			prefix[provider] = domain.ChatGPTModelPrefix
		}
	}
	ms := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	col := -1
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if col < 0 {
			for i, name := range f {
				if name == "images" {
					col = i
				}
			}
			if col >= 0 && (len(f) < 2 || f[0] != "provider" || f[1] != "model") {
				col = -1
			}
			continue
		}
		if len(f) <= col {
			continue
		}
		pre, ok := prefix[f[0]]
		if !ok {
			continue
		}
		if f[col] == "yes" {
			ms[pre+strings.TrimPrefix(f[1], "~")] = true
		}
	}
	return ms
}
