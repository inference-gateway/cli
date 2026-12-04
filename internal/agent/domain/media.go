package domain

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	sdk "github.com/inference-gateway/sdk"
)

// FileService handles file operations
type FileService interface {
	ListProjectFiles() ([]string, error)
	ReadFile(path string) (string, error)
	ValidateFile(path string) error
}

// ImageService handles image operations including loading and encoding
type ImageService interface {
	// ReadImageFromFile reads an image from a file path and returns it as a base64 attachment
	ReadImageFromFile(filePath string) (*ImageAttachment, error)
	// ReadImageFromBinary reads an image from binary data and returns it as a base64 attachment
	ReadImageFromBinary(imageData []byte, filename string) (*ImageAttachment, error)
	// ReadImageFromURL fetches an image from a URL and returns it as a base64 attachment
	ReadImageFromURL(ctx context.Context, imageURL string) (*ImageAttachment, error)
	// IsImageFile checks if a file is a supported image format
	IsImageFile(filePath string) bool
	// GenerateImage generates an image from prompt using model ("provider/name")
	// and returns the path of the saved file. A blank quality or size leaves the
	// provider's own default
	GenerateImage(ctx context.Context, model, prompt, quality, size string) (string, error)
	// EditImage edits the image at imagePath using prompt and model
	// ("provider/name") and returns the path of the saved file. A blank quality
	// or size leaves the provider's own default. A non-empty maskPath points to
	// a PNG whose transparent (alpha=0) areas mark the editable region. All
	// other pixels are preserved exactly.
	EditImage(ctx context.Context, model, prompt, imagePath, quality, size, maskPath string) (string, error)
	// CreateImageVariation creates a variation of the image at imagePath using
	// model ("provider/name") and returns the path of the saved file. A blank
	// size leaves the provider's own default
	CreateImageVariation(ctx context.Context, model, imagePath, size string) (string, error)
}

// SpeechService synthesizes speech through the gateway's Audio API, writing
// the audio to outPath. A non-empty voiceSamplePath is forwarded as a
// reference sample for zero-shot voice cloning.
type SpeechService interface {
	Synthesize(ctx context.Context, text, voiceSamplePath, outPath string) error
}

// MusicService composes a music clip from a text prompt through the gateway's
// Music API, writing the audio to outPath. A non-nil seconds caps the clip
// length in seconds. A non-nil instrumental requests a vocal-free clip. An
// omitted knob leaves the choice to the configured provider.
type MusicService interface {
	Compose(ctx context.Context, prompt, outPath string, seconds *float32, instrumental *bool) error
}

// SoundEffectService generates a short sound effect or ambience clip from a
// text prompt through the gateway's SFX API, writing WAV audio to outPath.
// A non-nil seconds caps the clip length in seconds. A non-nil loop requests
// a clip that loops seamlessly. An omitted knob leaves the choice to the
// configured provider.
type SoundEffectService interface {
	Generate(ctx context.Context, prompt, outPath string, seconds *float32, loop *bool) error
}

// VideoSoundEffectRequest is one video scoring call: the clip from disk, the
// optional guidance prompt, the optional scored window counted from its
// start, which track to return and whether the clip's speech stays under the
// generated sound. An omitted knob or a blank track leaves the choice to the
// gateway, which answers with the mix.
type VideoSoundEffectRequest struct {
	VideoPath      string
	Prompt         string
	Seconds        *float32
	StartSeconds   *float32
	Track          sdk.CreateSFXRequestOutput
	PreserveSpeech *bool
}

// VideoSoundEffectService scores a video clip from disk through the gateway's
// SFX API, writing the answered track to outPath and returning the saved
// path, whose extension matches the response content type.
type VideoSoundEffectService interface {
	Score(ctx context.Context, request VideoSoundEffectRequest, outPath string) (string, error)
}

// Transcript is what a recording says, in the shape of the gateway's
// verbose_json transcription: the language, the duration and the text, timed
// per segment and, when asked for, per word. Times are in seconds.
type Transcript struct {
	Language string              `json:"language"`
	Duration float64             `json:"duration"`
	Text     string              `json:"text"`
	Segments []TranscriptSegment `json:"segments,omitempty"`
	Words    []TranscriptWord    `json:"words,omitempty"`
}

// TranscriptSegment is one stretch of speech in a Transcript.
type TranscriptSegment struct {
	ID    int     `json:"id"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// TranscriptWord is one spoken word in a Transcript.
type TranscriptWord struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// TranscriptionService transcribes an audio file from disk through the
// gateway's transcription API, timing each word as well when words is set.
type TranscriptionService interface {
	Transcribe(ctx context.Context, audioPath string, words bool) (Transcript, error)
}

// VideoRequest is one video render: a prompt, required unless audio drives it,
// optional seconds and size, an optional avatar portrait with driving audio for
// lip-synced clips, and optional reference images that keep a subject
// consistent. The gateway rejects reference images together with a portrait.
type VideoRequest struct {
	Prompt         string
	Seconds        string
	Size           string
	AvatarPath     string
	AudioPath      string
	ReferencePaths []string
}

// IsAvatar reports whether the request is a lip-synced avatar render: the
// audio clip drives it, so it goes to the avatar model.
func (r VideoRequest) IsAvatar() bool {
	return r.AudioPath != ""
}

// VideoDubRequest is one dub: a clip the provider generates the sound for and
// re-renders with that sound as its new soundtrack. The prompt is optional
// guidance - the clip itself drives the result - a non-nil PreserveSpeech
// keeps the clip's own dialogue under the generated sound, and a non-nil
// StartSeconds starts the dubbed window that many seconds into the clip.
type VideoDubRequest struct {
	Prompt         string
	VideoPath      string
	PreserveSpeech *bool
	StartSeconds   *float32
}

// VideoService renders a video clip through the gateway's Videos API,
// writing MP4 content to outPath, and dubs an uploaded clip through the same
// API: it generates the sound that fits the clip and lays it onto the clip as
// its new soundtrack. Either render blocks until the gateway job completes,
// fails or the context ends.
type VideoService interface {
	Render(ctx context.Context, request VideoRequest, outPath string) error
	Dub(ctx context.Context, request VideoDubRequest, outPath string) error
}

// fileRefRe matches an `@<path>` token, the path running to the next whitespace.
var fileRefRe = regexp.MustCompile(`@([^\s]+)`)

// ExpandFileReferences replaces every `@<path>` token in content. A text file
// is inlined as a fenced block, a Markdown file as its `## Summary` section when
// it has one, and an image becomes a path note for the image tools. A path the
// file service rejects or cannot read stays in place as the raw token.
func ExpandFileReferences(content string, files FileService, images ImageService, supportsVision bool) string {
	if files == nil {
		return content
	}
	return fileRefRe.ReplaceAllStringFunc(content, func(token string) string {
		path := strings.TrimPrefix(token, "@")
		if err := files.ValidateFile(path); err != nil {
			return token
		}
		if images != nil && images.IsImageFile(path) {
			return ImageFileRef(path, supportsVision)
		}
		body, err := files.ReadFile(path)
		if err != nil {
			return token
		}
		if strings.HasSuffix(strings.ToLower(path), ".md") {
			if summary, found := MarkdownSummary(body); found {
				body = summary
			}
		}
		return fmt.Sprintf("File: %s\n```%s\n%s\n```\n", path, path, body)
	})
}

// MarkdownSummary returns the `## Summary` section of a Markdown document, up
// to the next second-level heading or horizontal rule, when it has a body.
func MarkdownSummary(content string) (string, bool) {
	var summaryLines []string
	inSummary := false
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "## Summary" {
			inSummary = true
			summaryLines = append(summaryLines, line)
			continue
		}
		if !inSummary {
			continue
		}
		if strings.HasPrefix(trimmed, "## ") || trimmed == "---" {
			break
		}
		summaryLines = append(summaryLines, line)
	}
	if len(summaryLines) < 2 {
		return "", false
	}
	return strings.TrimRight(strings.Join(summaryLines, "\n"), " \t\n") + "\n", true
}
