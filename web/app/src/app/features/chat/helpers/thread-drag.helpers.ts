/** DataTransfer type carrying a thread id when a sidebar thread is dragged onto the composer or a folder. */
export const THREAD_DRAG_MIME = 'text/thread-id';

/** `copy` attaches the thread to the composer, `move` puts it in a folder. */
export function startThreadDrag(event: DragEvent, threadId: string, effect: 'copy' | 'move' | 'copyMove'): void {
  if (!event.dataTransfer) return;
  event.dataTransfer.setData(THREAD_DRAG_MIME, threadId);
  event.dataTransfer.effectAllowed = effect;
}

export function isThreadDrag(event: DragEvent): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes(THREAD_DRAG_MIME);
}
