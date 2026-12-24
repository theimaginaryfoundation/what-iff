import {
  MAX_FILE_SIZE_BYTES,
  chatUploadRejection,
  isExtensionAllowedForChatUpload,
  isMimeOrExtensionAllowedForChatUpload,
} from './chat.constants';

describe('chat upload allowlist', () => {
  it('accepts WebP by extension, matching the API', () => {
    expect(isExtensionAllowedForChatUpload('sunset.webp')).toBe(true);
    expect(isExtensionAllowedForChatUpload('SUNSET.WEBP')).toBe(true);
  });

  it('accepts a WebP file whose browser MIME type is missing', () => {
    expect(isMimeOrExtensionAllowedForChatUpload(new File(['x'], 'sunset.webp', { type: '' }))).toBe(true);
    expect(isMimeOrExtensionAllowedForChatUpload(new File(['x'], 'sunset', { type: 'image/webp' }))).toBe(true);
  });

  it('accepts Mermaid files, as the API does', () => {
    expect(isExtensionAllowedForChatUpload('flow.mmd')).toBe(true);
    expect(isExtensionAllowedForChatUpload('flow.mermaid')).toBe(true);
    expect(isMimeOrExtensionAllowedForChatUpload(new File(['x'], 'flow', { type: 'text/vnd.mermaid' }))).toBe(true);
  });

  it('accepts data files and web project sources, as the API does', () => {
    for (const name of ['rows.jsonl', 'rows.tsv', 'app.yaml', 'app.yml', 'App.jsx', 'App.tsx', 'a.mjs', 'a.mts', 'a.scss', 'a.sass']) {
      expect(isMimeOrExtensionAllowedForChatUpload(new File(['x'], name, { type: '' })), name).toBe(true);
    }
  });

  it('still refuses types the API does not take', () => {
    expect(isMimeOrExtensionAllowedForChatUpload(new File(['x'], 'drawing.svg', { type: 'image/svg+xml' }))).toBe(false);
    expect(isExtensionAllowedForChatUpload('photo.heic')).toBe(false);
  });

  it('says why a file is refused', () => {
    const large = new File([new Uint8Array(MAX_FILE_SIZE_BYTES + 1)], 'scan.pdf', { type: 'application/pdf' });
    expect(chatUploadRejection(large)).toBe('"scan.pdf" is over the 10 MB limit.');
    expect(chatUploadRejection(new File(['x'], 'setup.exe'))).toBe('"setup.exe" is not a supported file type.');
    expect(chatUploadRejection(new File(['x'], 'notes.txt'))).toBeNull();
  });
});
