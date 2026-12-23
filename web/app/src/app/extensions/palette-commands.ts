import type { PaletteCommand } from '../core/services/command-palette.service';

/**
 * Extra command-palette commands (swap-point file).
 *
 * The open-source build adds none. A private build replaces this file to add
 * its own (e.g. "Browse the marketplace"). The app layout calls it once, in an
 * injection context, and registers what it returns next to its own commands,
 * so a replacement may `inject()` the services its commands need.
 *
 * The import is type-only so this file and the palette service form no runtime cycle.
 */
export function extraPaletteCommands(): PaletteCommand[] {
  return [];
}
