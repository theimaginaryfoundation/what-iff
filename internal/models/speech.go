package models

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// ModelKind is what a model does (ADR 0x052 §2). Every model before speech is a
// chat model; speech and transcription models are never offered for chat, and a
// chat model is never offered as a voice or for dictation.
type ModelKind string

const (
	ModelKindChat          ModelKind = "chat"
	ModelKindSpeech        ModelKind = "speech"
	ModelKindTranscription ModelKind = "transcription"
)

// Valid reports whether k is a known kind.
func (k ModelKind) Valid() bool {
	switch k {
	case ModelKindChat, ModelKindSpeech, ModelKindTranscription:
		return true
	}
	return false
}

// IsAudio reports whether k is a speech or transcription kind.
func (k ModelKind) IsAudio() bool {
	return k == ModelKindSpeech || k == ModelKindTranscription
}

// SpeechVoice is one base voice a speech model offers.
type SpeechVoice = modeltypes.SpeechVoice

// SpeechAdapter names the client that talks to a speech or transcription model
// (ADR 0x052 §3).
type SpeechAdapter string

const (
	// SpeechAdapterOpenAIAudio speaks OpenAI's audio routes: /audio/speech and
	// multipart /audio/transcriptions. OpenAI (transcription), Mistral and Z.AI
	// (transcription), OpenRouter, Ollama and Custom connections.
	SpeechAdapterOpenAIAudio SpeechAdapter = "openai_audio"
	// SpeechAdapterGemini speaks the Gemini API's native v1beta Interactions API.
	SpeechAdapterGemini SpeechAdapter = "gemini"
	// SpeechAdapterQwen speaks DashScope's native speech synthesis, and Qwen ASR
	// through compatible-mode chat completions.
	SpeechAdapterQwen SpeechAdapter = "qwen"
	// SpeechAdapterMistral speaks Mistral's /audio/speech, which takes voice_id
	// and answers with base64 JSON rather than audio bytes.
	SpeechAdapterMistral SpeechAdapter = "mistral"
)

// AudioFormat is an audio container a speech model returns or a transcription
// model accepts.
type AudioFormat string

const (
	AudioFormatMP3  AudioFormat = "mp3"
	AudioFormatWAV  AudioFormat = "wav"
	AudioFormatWebM AudioFormat = "webm" // Opus in WebM: Chromium and Firefox recordings
	AudioFormatMP4  AudioFormat = "mp4"  // AAC in MP4/M4A: Safari recordings
	AudioFormatOgg  AudioFormat = "ogg"
	AudioFormatFLAC AudioFormat = "flac"
)

// MIMEType is the format's media type.
func (f AudioFormat) MIMEType() string {
	switch f {
	case AudioFormatMP3:
		return "audio/mpeg"
	case AudioFormatWAV:
		return "audio/wav"
	case AudioFormatWebM:
		return "audio/webm"
	case AudioFormatMP4:
		return "audio/mp4"
	case AudioFormatOgg:
		return "audio/ogg"
	case AudioFormatFLAC:
		return "audio/flac"
	}
	return "application/octet-stream"
}

// KnownSpeechModel is what the app knows about one speech or transcription
// model that a provider's listing does not say (ADR 0x052 §2).
type KnownSpeechModel struct {
	Provider    ModelProvider
	ID          string
	DisplayName string
	Kind        ModelKind
	Adapter     SpeechAdapter
	// Voices are the model's base voices (speech models only).
	Voices []SpeechVoice
	// Style is whether the model takes a free-text style instruction.
	Style bool
	// MaxInputChars is the most text one synthesis request carries (speech): the
	// provider's limit, or less where its audio is large (Gemini answers in WAV,
	// so a segment is kept to about two minutes).
	MaxInputChars int
	// MaxClipSeconds and MaxClipBytes bound one transcription clip; zero is no
	// limit the provider documents.
	MaxClipSeconds int
	MaxClipBytes   int64
	// Formats are the formats a speech model returns, preferred first, or the
	// formats a transcription model accepts.
	Formats []AudioFormat
}

// AcceptsFormat reports whether a transcription model takes f.
func (m KnownSpeechModel) AcceptsFormat(f AudioFormat) bool {
	return slices.Contains(m.Formats, f)
}

func voices(names ...string) []SpeechVoice {
	out := make([]SpeechVoice, len(names))
	for i, n := range names {
		out[i] = SpeechVoice{ID: n, Name: n}
	}
	return out
}

// geminiVoices are the Gemini 3.8 TTS models' 30 prebuilt voices.
var geminiVoices = voices(
	"Zephyr", "Puck", "Charon", "Kore", "Fenrir", "Leda", "Orus", "Aoede", "Callirrhoe", "Autonoe",
	"Enceladus", "Iapetus", "Umbriel", "Algieba", "Despina", "Erinome", "Algenib", "Rasalgethi", "Laomedeia", "Achernar",
	"Alnilam", "Schedar", "Gacrux", "Pulcherrima", "Achird", "Zubenelgenubi", "Vindemiatrix", "Sadachbia", "Sadaltager", "Sulafat",
)

// qwenAudio31Voices are qwen-audio-3.1-tts-flash system voices for English and
// the multilingual set. The model has many more (mostly Mandarin and dialect
// voices); a deployment that wants them adds them by id.
var qwenAudio31Voices = []SpeechVoice{
	{ID: "Emily_v3.1", Name: "Emily"}, {ID: "Luna_v3.1", Name: "Luna"}, {ID: "Eric_v3.1", Name: "Eric"},
	{ID: "Luca_v3.1", Name: "Luca"}, {ID: "Abby_v3.1", Name: "Abby"}, {ID: "Annie_v3.1", Name: "Annie"},
	{ID: "Ava_v3.1", Name: "Ava"}, {ID: "Beth_v3.1", Name: "Beth"}, {ID: "Betty_v3.1", Name: "Betty"},
	{ID: "Cally_v3.1", Name: "Cally"}, {ID: "Cindy_v3.1", Name: "Cindy"}, {ID: "Donna_v3.1", Name: "Donna"},
	{ID: "Andy_v3.1", Name: "Andy"}, {ID: "Brian_v3.1", Name: "Brian"}, {ID: "David_v3.1", Name: "David"},
	{ID: "loongbella_v3.1", Name: "Bella (Mandarin and English)"},
	{ID: "longanhuan_v3.1", Name: "Anhuan (multilingual)"}, {ID: "longanlingxin_v3.1", Name: "Anlingxin (multilingual)"},
	{ID: "longanfengyue_v3.1", Name: "Anfengyue (multilingual)"}, {ID: "xunanchuan_v3.1", Name: "Nanchuan (multilingual)"},
}

// voxtralTTS3Voices are voxtral-mini-tts-3-0's preset voices, as Mistral's /audio/voices lists
// them (66, checked live 2026-11-30): its own, and Voxtral 2's emotion presets, which it takes too.
var voxtralTTS3Voices = []SpeechVoice{
	{ID: "voice_3150", Name: "James"},
	{ID: "gb_jane_confident", Name: "Jane, Confident"},
	{ID: "gb_jane_confused", Name: "Jane, Confused"},
	{ID: "gb_jane_curious", Name: "Jane, Curious"},
	{ID: "gb_jane_frustrated", Name: "Jane, Frustrated"},
	{ID: "gb_jane_jealousy", Name: "Jane, Jealousy"},
	{ID: "gb_jane_neutral", Name: "Jane, Neutral"},
	{ID: "gb_jane_sad", Name: "Jane, Sad"},
	{ID: "gb_jane_sarcasm", Name: "Jane, Sarcasm"},
	{ID: "gb_jane_shameful", Name: "Jane, Shameful"},
	{ID: "voice_447", Name: "Margaret"},
	{ID: "en_paul_angry", Name: "Paul, Angry"},
	{ID: "en_paul_cheerful", Name: "Paul, Cheerful"},
	{ID: "en_paul_confident", Name: "Paul, Confident"},
	{ID: "en_paul_excited", Name: "Paul, Excited"},
	{ID: "en_paul_frustrated", Name: "Paul, Frustrated"},
	{ID: "en_paul_happy", Name: "Paul, Happy"},
	{ID: "en_paul_neutral", Name: "Paul, Neutral"},
	{ID: "en_paul_sad", Name: "Paul, Sad"},
	{ID: "voice_485", Name: "Rob"},
	{ID: "voice_478", Name: "Sheila"},
	{ID: "voice_1788", Name: "David (British)"},
	{ID: "voice_591", Name: "Fred (British)"},
	{ID: "voice_590", Name: "Harriet (British)"},
	{ID: "voice_3147", Name: "Howard (British)"},
	{ID: "voice_3149", Name: "Hugo (British)"},
	{ID: "voice_1787", Name: "Mary (British)"},
	{ID: "gb_oliver_angry", Name: "Oliver, Angry (British)"},
	{ID: "gb_oliver_cheerful", Name: "Oliver, Cheerful (British)"},
	{ID: "gb_oliver_confident", Name: "Oliver, Confident (British)"},
	{ID: "gb_oliver_curious", Name: "Oliver, Curious (British)"},
	{ID: "gb_oliver_excited", Name: "Oliver, Excited (British)"},
	{ID: "gb_oliver_neutral", Name: "Oliver, Neutral (British)"},
	{ID: "gb_oliver_sad", Name: "Oliver, Sad (British)"},
	{ID: "voice_1786", Name: "Sky (British)"},
	{ID: "voice_479", Name: "Maryam (Arabic)"},
	{ID: "voice_3143", Name: "Jordi (Catalan)"},
	{ID: "voice_3142", Name: "Mei (Chinese)"},
	{ID: "voice_3145", Name: "Lotte (Dutch)"},
	{ID: "voice_3141", Name: "Camille (French)"},
	{ID: "voice_589", Name: "Lea (French)"},
	{ID: "voice_3137", Name: "Manon (French)"},
	{ID: "voice_592", Name: "Marie (French)"},
	{ID: "fr_marie_angry", Name: "Marie, Angry (French)"},
	{ID: "fr_marie_curious", Name: "Marie, Curious (French)"},
	{ID: "fr_marie_excited", Name: "Marie, Excited (French)"},
	{ID: "fr_marie_happy", Name: "Marie, Happy (French)"},
	{ID: "fr_marie_neutral", Name: "Marie, Neutral (French)"},
	{ID: "fr_marie_sad", Name: "Marie, Sad (French)"},
	{ID: "voice_481", Name: "Heidi (German)"},
	{ID: "voice_3139", Name: "Ananya (Hindi)"},
	{ID: "voice_3153", Name: "Himanshu (Hindi)"},
	{ID: "voice_3146", Name: "Olivia (Hungarian)"},
	{ID: "voice_482", Name: "Lorenzo (Italian)"},
	{ID: "voice_3133", Name: "Haruto (Japanese)"},
	{ID: "voice_3135", Name: "Jin (Korean)"},
	{ID: "voice_3136", Name: "Sung (Korean)"},
	{ID: "voice_3134", Name: "Lars (Norwegian)"},
	{ID: "voice_3154", Name: "Leon (Polish)"},
	{ID: "voice_480", Name: "Gabriela (Portuguese)"},
	{ID: "voice_3155", Name: "Irina (Romanian)"},
	{ID: "voice_3132", Name: "Tatiana (Russian)"},
	{ID: "voice_483", Name: "Elena (Spanish)"},
	{ID: "voice_3138", Name: "Oran (Turkish)"},
	{ID: "voice_3140", Name: "Taras (Ukrainian)"},
	{ID: "voice_3144", Name: "Huong (Vietnamese)"},
}

// broadTranscriptionFormats are what browsers record in natively, plus the common files.
var broadTranscriptionFormats = []AudioFormat{
	AudioFormatWebM, AudioFormatMP4, AudioFormatOgg, AudioFormatWAV, AudioFormatMP3, AudioFormatFLAC,
}

// knownSpeechModels is the known speech models table (ADR 0x052 §2). It is kept
// by hand: voice catalogues and model ids change faster than chat models do.
// OpenAI's synthesis models are absent on purpose: they shut down 2027-01-06.
var knownSpeechModels = []KnownSpeechModel{
	{
		Provider: ModelProviderGoogle, ID: "gemini-3.8-flash-tts", DisplayName: "Gemini 3.8 Flash TTS",
		Kind: ModelKindSpeech, Adapter: SpeechAdapterGemini, Voices: geminiVoices, Style: true,
		MaxInputChars: 2000, Formats: []AudioFormat{AudioFormatWAV},
	},
	{
		Provider: ModelProviderGoogle, ID: "gemini-3.8-flash-lite-tts", DisplayName: "Gemini 3.8 Flash-Lite TTS",
		Kind: ModelKindSpeech, Adapter: SpeechAdapterGemini, Voices: geminiVoices, Style: true,
		MaxInputChars: 2000, Formats: []AudioFormat{AudioFormatWAV},
	},
	{
		Provider: ModelProviderQwen, ID: "qwen-audio-3.1-tts-flash", DisplayName: "Qwen Audio 3.1 TTS Flash",
		Kind: ModelKindSpeech, Adapter: SpeechAdapterQwen, Voices: qwenAudio31Voices, Style: true,
		MaxInputChars: 600, Formats: []AudioFormat{AudioFormatMP3, AudioFormatWAV},
	},
	{
		Provider: ModelProviderMistral, ID: "voxtral-mini-tts-3-0", DisplayName: "Voxtral Mini TTS 3",
		Kind: ModelKindSpeech, Adapter: SpeechAdapterMistral, Voices: voxtralTTS3Voices,
		MaxInputChars: 2000, Formats: []AudioFormat{AudioFormatMP3, AudioFormatWAV},
	},
	{
		Provider: ModelProviderOpenAI, ID: "gpt-transcribe", DisplayName: "GPT Transcribe",
		Kind: ModelKindTranscription, Adapter: SpeechAdapterOpenAIAudio,
		MaxClipBytes: 25 << 20, Formats: broadTranscriptionFormats,
	},
	{
		Provider: ModelProviderGoogle, ID: "gemini-3.5-transcribe", DisplayName: "Gemini 3.5 Transcribe",
		Kind: ModelKindTranscription, Adapter: SpeechAdapterGemini,
		MaxClipSeconds: 3600, Formats: broadTranscriptionFormats,
	},
	{
		Provider: ModelProviderQwen, ID: "qwen3-asr-flash", DisplayName: "Qwen3 ASR Flash",
		Kind: ModelKindTranscription, Adapter: SpeechAdapterQwen,
		// 10 MB of base64 is about 7.5 MB of audio.
		MaxClipSeconds: 300, MaxClipBytes: 7 << 20, Formats: []AudioFormat{AudioFormatWAV, AudioFormatMP3},
	},
	{
		Provider: ModelProviderMistral, ID: "voxtral-mini-transcribe-3-0", DisplayName: "Voxtral Mini Transcribe 3",
		Kind: ModelKindTranscription, Adapter: SpeechAdapterOpenAIAudio,
		Formats: []AudioFormat{AudioFormatWAV, AudioFormatMP3},
	},
	{
		Provider: ModelProviderZAI, ID: "glm-asr-2512", DisplayName: "GLM ASR",
		Kind: ModelKindTranscription, Adapter: SpeechAdapterOpenAIAudio,
		MaxClipSeconds: 30, MaxClipBytes: 25 << 20, Formats: []AudioFormat{AudioFormatWAV, AudioFormatMP3},
	},
}

// KnownSpeechModels returns the known speech and transcription models a
// built-in provider offers, in table order.
func KnownSpeechModels(provider ModelProvider) []KnownSpeechModel {
	var out []KnownSpeechModel
	for _, m := range knownSpeechModels {
		if m.Provider == provider {
			out = append(out, m)
		}
	}
	return out
}

// LookupKnownSpeechModel returns the table's entry for a built-in provider's
// model id.
func LookupKnownSpeechModel(provider ModelProvider, id string) (KnownSpeechModel, bool) {
	for _, m := range knownSpeechModels {
		if m.Provider == provider && m.ID == id {
			return m, true
		}
	}
	return KnownSpeechModel{}, false
}

// IsKnownSpeechModelID reports whether id is in the table for any provider,
// so a listing filter that drops audio models can keep the ones we can use.
func IsKnownSpeechModelID(id string) bool {
	return slices.ContainsFunc(knownSpeechModels, func(m KnownSpeechModel) bool { return m.ID == id })
}

const (
	// MaxSpeechVoices bounds the voices one speech model offers.
	MaxSpeechVoices     = 200
	maxSpeechVoiceIDLen = 200
	maxSpeechVoiceName  = 100
)

var (
	// ErrInvalidSpeechVoices is returned for a speech model with no voices, too
	// many, or a voice with a missing or overlong id or name.
	ErrInvalidSpeechVoices = fmt.Errorf("a voice model needs 1 to %d voices, each with an id of at most %d characters and a name of at most %d", MaxSpeechVoices, maxSpeechVoiceIDLen, maxSpeechVoiceName)
	// ErrInvalidModelKind is returned for a kind other than chat, speech or transcription.
	ErrInvalidModelKind = errors.New("a model's kind must be chat, speech or transcription")
)

// NormalizeSpeechVoices trims each voice, names an unnamed one after its id,
// drops repeated ids, and refuses an empty, overlong or oversized list.
func NormalizeSpeechVoices(in []SpeechVoice) ([]SpeechVoice, error) {
	if len(in) == 0 || len(in) > MaxSpeechVoices {
		return nil, ErrInvalidSpeechVoices
	}
	seen := make(map[string]bool, len(in))
	out := make([]SpeechVoice, 0, len(in))
	for _, v := range in {
		id, name := strings.TrimSpace(v.ID), strings.TrimSpace(v.Name)
		if name == "" {
			name = id
		}
		if id == "" || utf8.RuneCountInString(id) > maxSpeechVoiceIDLen || utf8.RuneCountInString(name) > maxSpeechVoiceName {
			return nil, ErrInvalidSpeechVoices
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, SpeechVoice{ID: id, Name: name})
	}
	return out, nil
}

// ResolveSpeechModel decides a new model's kind and voices: the known table's
// kind for a model it knows, else the requested kind, else chat; for a speech
// model, the requested voices, else the table's. A speech model must end up
// with at least one voice.
func ResolveSpeechModel(provider ModelProvider, id string, kind ModelKind, requested []SpeechVoice) (ModelKind, []SpeechVoice, error) {
	known, isKnown := LookupKnownSpeechModel(provider, id)
	switch {
	case isKnown:
		kind = known.Kind
	case kind == "":
		kind = ModelKindChat
	case !kind.Valid():
		return "", nil, ErrInvalidModelKind
	}
	if kind != ModelKindSpeech {
		return kind, nil, nil
	}
	if requested != nil {
		v, err := NormalizeSpeechVoices(requested)
		if err != nil {
			return "", nil, err
		}
		if isKnown && len(known.Voices) > 0 {
			// A known model's voices can be narrowed or renamed, not invented: the provider
			// refuses a voice it doesn't have, and only when someone presses play.
			if err := knownVoicesOnly(known, v); err != nil {
				return "", nil, err
			}
		}
		return kind, v, nil
	}
	if isKnown && len(known.Voices) > 0 {
		return kind, append([]SpeechVoice(nil), known.Voices...), nil
	}
	return "", nil, ErrInvalidSpeechVoices
}

// CheckSpeechVoices normalises voices for a speech model and, for one the known table
// has, refuses a voice it doesn't offer.
func CheckSpeechVoices(provider ModelProvider, id string, voices []SpeechVoice) ([]SpeechVoice, error) {
	v, err := NormalizeSpeechVoices(voices)
	if err != nil {
		return nil, err
	}
	if known, ok := LookupKnownSpeechModel(provider, id); ok && len(known.Voices) > 0 {
		if err := knownVoicesOnly(known, v); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// knownVoicesOnly refuses a voice the known model doesn't offer.
func knownVoicesOnly(known KnownSpeechModel, voices []SpeechVoice) error {
	for _, v := range voices {
		found := false
		for _, k := range known.Voices {
			if k.ID == v.ID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: %s has no voice %q", ErrInvalidSpeechVoices, known.ID, v.ID)
		}
	}
	return nil
}
