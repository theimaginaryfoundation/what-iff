import { VoiceCommandControl } from '../features/chat/components/dictation-button/voice-command-control';

/** Hosted builds may bind a local-only voice command recognizer. OSS remains tap/keyboard only. */
export function createVoiceCommandControl(): VoiceCommandControl | null {
  return null;
}
