/**
 * Whether a key press belongs to an input method, such as the Enter that picks a Japanese or
 * Chinese candidate. Safari ends the composition before that Enter and marks it only by code 229.
 */
export function isInputMethodKey(event: KeyboardEvent): boolean {
  return event.isComposing || event.keyCode === 229;
}
