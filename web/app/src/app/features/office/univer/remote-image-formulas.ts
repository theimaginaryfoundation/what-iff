import { escapeHtml } from '../../../core/utils/escape-html';
import { hostOf } from '../../../core/utils/remote-media.helpers';
import { isOwnUrl } from '../../../core/utils/request-origin.helpers';

/** The part of Univer's command service this needs. */
interface Commands {
  beforeCommandExecuted(listener: (command: { id: string; params?: object }) => void): unknown;
}

/** What an IMAGE() formula worked out to, in the mutation that hands it to the grid to load. */
interface ImageFormula {
  source: string;
}

/**
 * Shows a label in place of a picture on another site that an IMAGE() formula asks for. The grid
 * loads those pictures as soon as a workbook is opened, and a workbook can come from anyone. The
 * formula itself, and so the saved file, is unchanged; the formula bar shows its address.
 * `mutationId` is SetImageFormulaDataMutation's, which carries every result, from the worker too.
 */
export function labelRemoteImageFormulas(commands: Commands, mutationId: string): void {
  commands.beforeCommandExecuted(command => {
    if (command.id !== mutationId) return;
    for (const image of (command.params as { imageFormulaData?: ImageFormula[] } | undefined)?.imageFormulaData ?? []) {
      if (!isOwnUrl(image.source)) image.source = label(`Image from ${hostOf(image.source)}`);
    }
  });
}

/** A line of text as a picture. */
function label(text: string): string {
  const width = Math.ceil(text.length * 6.5) + 8;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="16"><text x="4" y="12" font-family="Arial" font-size="11" fill="#6B7280">${escapeHtml(text)}</text></svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
