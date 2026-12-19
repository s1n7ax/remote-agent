package pi

import (
	"reflect"
	"testing"
)

func TestParseImageModels(t *testing.T) {
	out := []byte(`Warning: something first
provider    model                               context  max-out  thinking  images
openrouter  ~anthropic/claude-sonnet-latest     1M       128K     yes       yes
openrouter  ~deepseek/deepseek-pro-latest       1.0M     393.2K   yes       no
openrouter  google/gemini-3-pro-image           65.5K    32.8K    yes       yes
openrouter  openai/gpt-6.2-sol                  272K     128K     yes       yes
openai      gpt-6.2-sol                         272K     128K     yes       yes
openai      o3-mini                             200K     100K     yes       no

other       some/model                          1M       1M       no        yes
`)
	got := ParseImageModels(out)
	want := map[string]bool{
		"anthropic/claude-sonnet-latest": true, "google/gemini-3-pro-image": true, "openai/gpt-6.2-sol": true,
		// The same model on the ChatGPT plan is a model value of its own.
		"chatgpt/gpt-6.2-sol": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := ParseImageModels([]byte("no header here\nopenrouter a/b yes\n")); len(got) != 0 {
		t.Fatalf("without a header nothing is parsed, got %v", got)
	}
}
