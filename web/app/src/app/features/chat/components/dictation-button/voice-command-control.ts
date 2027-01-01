/** A build may opt into a foreground, explicitly armed dictation command source.
 * Audio must stay on the device until the existing recorder is started.
 */
export type VoiceDictationCommand = 'start' | 'stop' | 'cancel' | 'disarm';

export interface VoiceCommandCallbacks {
  ready(): void;
  command(command: VoiceDictationCommand, stream: MediaStream): void;
  failure(message: string): void;
}

export interface VoiceCommandControl {
  /** Called from a real user gesture; only one session at a time. */
  arm(callbacks: VoiceCommandCallbacks): void;
  /** Release all microphone resources and invalidate pending callbacks. */
  disarm(): void;
}

/** A stop command is itself recorded; remove only its exact trailing transcription, if present.
 * Provider transcription may render it differently; the draft always remains editable.
 */
export function withoutVoiceStop(text: string): string {
  return text.replace(/(?:^|\s+)hey[\s,]+what[\s-]*iff?[\s,]+stop\s+dictation[.!?,]*\s*$/i, '').trimEnd();
}
