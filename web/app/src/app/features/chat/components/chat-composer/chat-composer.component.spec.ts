import { SpeechService } from '../../../../core/services/speech.service';
import type { MockedObject } from 'vitest';
import { RITUAL_SKILL_FIELD_DEFAULTS } from '../../../../core/models/ritual.model';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { HttpErrorResponse, provideHttpClient, withXhr } from '@angular/common/http';
import { of, throwError } from 'rxjs';

import { FileAttachment } from '../../../../core/models/file-attachment.model';
import { ImageGalleryService } from '../../../../core/services/image-gallery.service';
import { RitualService } from '../../../../core/services/ritual.service';
import { MoodService } from '../../../../core/services/mood.service';
import { ChatComposerComponent } from './chat-composer.component';
import { Mood } from '../../../../core/models/mood.model';
import { TEXT_LIMIT_HARD_MAX, TEXT_LIMIT_WARNING_THRESHOLD } from '../../../../core/constants/text-limits.constants';

const TEST_MODES: Mood[] = [
  {
    id: 'mode-writing',
    name: 'Writing',
    description: 'Drafting mode',
    prompt_snippet: 'Be warm.',
    image_ids: [],
    ritual_ids: [],
    personality_ids: ['persona-1'],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'mode-review',
    name: 'Code Review',
    description: 'Review mode',
    prompt_snippet: 'Be strict.',
    image_ids: [],
    ritual_ids: [],
    personality_ids: ['persona-1'],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

describe('ChatComposerComponent', () => {
  type RitualServiceMock = Pick<MockedObject<RitualService>, 'getAvailableRituals'>;
  type ImageGalleryServiceMock = Pick<MockedObject<ImageGalleryService>, 'listImages' | 'referenceImage' | 'getImageUrl'>;
  type MoodServiceMock = Pick<MockedObject<MoodService>, 'listMoods'>;

  let fixture: ComponentFixture<ChatComposerComponent>;
  let ritualService: RitualServiceMock;
  let imageGallery: ImageGalleryServiceMock;
  let moodService: MoodServiceMock;

  beforeEach(async () => {
    ritualService = {
      getAvailableRituals: vi.fn().mockName('RitualService.getAvailableRituals'),
    } as unknown as RitualServiceMock;
    ritualService.getAvailableRituals.mockReturnValue(
      of({
        results: [
          {
            ...RITUAL_SKILL_FIELD_DEFAULTS,
            id: 'r1',
            name: 'Alpha',
            description: '',
            content: '',
            hotkeys: '',
            personality_id: null,
            created_at: '',
            updated_at: '',
          },
        ],
        total_count: 1,
        page: 1,
      }),
    );

    imageGallery = {
      listImages: vi.fn().mockName('ImageGalleryService.listImages'),
      referenceImage: vi.fn().mockName('ImageGalleryService.referenceImage'),
      getImageUrl: vi.fn().mockName('ImageGalleryService.getImageUrl'),
    } as unknown as ImageGalleryServiceMock;
    imageGallery.listImages.mockReturnValue(of({ results: [], total_count: 0, page: 1, page_size: 30 }));
    imageGallery.referenceImage.mockReturnValue(
      of({
        id: 'ref-1',
        user_id: 'u-1',
        name: 'ref.png',
        file_type: 'image/png',
        created_at: '2026-01-01T00:00:00Z',
      }),
    );
    imageGallery.getImageUrl.mockReturnValue('/api/image-gallery/x?size=thumbnail');

    moodService = {
      listMoods: vi.fn().mockName('MoodService.listMoods'),
    } as unknown as MoodServiceMock;
    moodService.listMoods.mockReturnValue(of({ results: TEST_MODES, total_count: TEST_MODES.length, page: 1 }));

    await TestBed.configureTestingModule({
      imports: [ChatComposerComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        { provide: RitualService, useValue: ritualService },
        { provide: ImageGalleryService, useValue: imageGallery },
        { provide: MoodService, useValue: moodService },
        { provide: SpeechService, useValue: { dictation: signal(null), loadDictation: () => Promise.resolve({ available: false }) } },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatComposerComponent);
    fixture.componentRef.setInput('draft', 'hello');
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentRef.setInput('personalityId', 'persona-1');
    fixture.componentInstance.draftChange.subscribe(value => {
      fixture.componentRef.setInput('draft', value);
      fixture.detectChanges();
    });
    fixture.detectChanges();
  });

  it('inserts a dictated transcript at the caret, set off by spaces, without sending', () => {
    const sent = vi.fn();
    fixture.componentInstance.send.subscribe(sent);
    const ta = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;
    ta.value = 'hello';
    ta.setSelectionRange(5, 5);
    fixture.componentInstance.insertDictation('  buy milk ');
    expect(ta.value).toBe('hello buy milk');
    expect(sent).not.toHaveBeenCalled();
  });

  it('sends on Enter', () => {
    const spy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(spy);

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(spy).toHaveBeenCalledWith('hello');
  });

  it.each([
    ['while composing', { isComposing: true }],
    ['just after composing, as Safari reports it', { keyCode: 229 }],
  ])('leaves the Enter that accepts an input-method candidate alone (%s)', (_when, init) => {
    const sent = vi.fn();
    fixture.componentInstance.send.subscribe(sent);
    const enter = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true, ...init });

    fixture.componentInstance.onKeydown(enter);

    expect(sent).not.toHaveBeenCalled();
    expect(enter.defaultPrevented).toBe(false);
  });

  it('keeps Shift+Enter as a newline action', () => {
    const spy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(spy);

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', shiftKey: true }));

    expect(spy).not.toHaveBeenCalled();
  });

  it('treats Enter as a newline (not send) on soft-keyboard devices', () => {
    const spy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(spy);
    fixture.componentInstance.softKeyboard.set(true);

    const event = new KeyboardEvent('keydown', { key: 'Enter' });
    const prevent = vi.spyOn(event, 'preventDefault').mockReturnValue(undefined);
    fixture.componentInstance.onKeydown(event);

    expect(spy).not.toHaveBeenCalled();
    expect(prevent).not.toHaveBeenCalled();
  });

  it('attaches images pasted into the composer', () => {
    const filesSpy = vi.fn().mockName('filesSelected');
    fixture.componentInstance.filesSelected.subscribe(filesSpy);

    const image = new File(['x'], 'screenshot.png', { type: 'image/png' });
    const event = {
      clipboardData: {
        items: [{ kind: 'file', type: 'image/png', getAsFile: () => image }],
      },
      preventDefault: vi.fn().mockName('preventDefault'),
    } as unknown as ClipboardEvent;

    fixture.componentInstance.onPaste(event);

    expect(event.preventDefault).toHaveBeenCalled();
    const emitted = vi.mocked(filesSpy).mock.lastCall![0] as File[];
    expect(emitted.length).toBe(1);
    expect(emitted[0].type).toBe('image/png');
  });

  it('attaches non-image files pasted into the composer', () => {
    const filesSpy = vi.fn().mockName('filesSelected');
    fixture.componentInstance.filesSelected.subscribe(filesSpy);

    const pdf = new File(['x'], 'report.pdf', { type: 'application/pdf' });
    const event = {
      clipboardData: {
        items: [{ kind: 'file', type: 'application/pdf', getAsFile: () => pdf }],
      },
      preventDefault: vi.fn().mockName('preventDefault'),
    } as unknown as ClipboardEvent;

    fixture.componentInstance.onPaste(event);

    expect(event.preventDefault).toHaveBeenCalled();
    const emitted = vi.mocked(filesSpy).mock.lastCall![0] as File[];
    expect(emitted.length).toBe(1);
    expect(emitted[0].name).toBe('report.pdf');
  });

  it('ignores non-file clipboard content on paste', () => {
    const filesSpy = vi.fn().mockName('filesSelected');
    fixture.componentInstance.filesSelected.subscribe(filesSpy);

    const event = {
      clipboardData: {
        items: [{ kind: 'string', type: 'text/plain', getAsFile: () => null }],
        getData: () => '',
      },
      preventDefault: vi.fn().mockName('preventDefault'),
    } as unknown as ClipboardEvent;

    fixture.componentInstance.onPaste(event);

    expect(event.preventDefault).not.toHaveBeenCalled();
    expect(filesSpy).not.toHaveBeenCalled();
  });

  it('names pasted files that arrive without a filename', () => {
    const filesSpy = vi.fn().mockName('filesSelected');
    fixture.componentInstance.filesSelected.subscribe(filesSpy);

    const image = new File(['x'], '', { type: 'image/png' });
    const event = {
      clipboardData: {
        items: [{ kind: 'file', type: 'image/png', getAsFile: () => image }],
      },
      preventDefault: vi.fn().mockName('preventDefault'),
    } as unknown as ClipboardEvent;

    fixture.componentInstance.onPaste(event);

    const emitted = vi.mocked(filesSpy).mock.lastCall![0] as File[];
    expect(emitted[0].name).toMatch(/^pasted-file-\d+\.png$/);
  });

  describe('files that cannot be attached', () => {
    const refused = new File(['x'], 'setup.exe');
    const notes = new File(['x'], 'notes.txt', { type: 'text/plain' });
    const notice = () => {
      fixture.detectChanges();
      return fixture.nativeElement.querySelector('.composer__thread-notice')?.textContent;
    };

    it.each<[string, (files: File[]) => void]>([
      ['picked', files => fixture.componentInstance.onFileInput({ target: { files, value: '' } } as unknown as Event)],
      [
        'dropped',
        files =>
          fixture.componentInstance.onDrop({
            preventDefault: () => undefined,
            dataTransfer: { files, getData: () => '' },
          } as unknown as DragEvent),
      ],
      [
        'pasted',
        files =>
          fixture.componentInstance.onPaste({
            preventDefault: () => undefined,
            clipboardData: { items: files.map(file => ({ kind: 'file', getAsFile: () => file })) },
          } as unknown as ClipboardEvent),
      ],
    ])('are named when %s, and the others still attached', (_how, add) => {
      const selected = vi.fn();
      fixture.componentInstance.filesSelected.subscribe(selected);

      add([refused, notes, new File(['x'], 'other.exe')]);

      expect(selected).toHaveBeenCalledExactlyOnceWith([notes]);
      expect(notice()).toContain('"setup.exe" is not a supported file type. 1 more could not be attached either.');
    });

    it('hold the send when an upload failed, rather than sending without the file', () => {
      const sent = vi.fn();
      fixture.componentInstance.send.subscribe(sent);
      fixture.componentRef.setInput('attachments', [{ clientKey: 'k', file: notes, isUploading: false, uploadError: 'Upload failed' }]);

      fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

      expect(sent).not.toHaveBeenCalled();
      expect(notice()).toContain('"notes.txt" did not upload.');
    });
  });

  it('does not send when thread is archived', () => {
    const spy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(spy);
    fixture.componentRef.setInput('threadArchived', true);
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(spy).not.toHaveBeenCalled();
    expect(fixture.nativeElement.textContent).toContain('archived');
  });

  it('does not send while attachments are uploading', () => {
    const spy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(spy);
    fixture.componentRef.setInput('attachments', [{ file: new File(['hello'], 'notes.txt', { type: 'text/plain' }), isUploading: true }]);
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(spy).not.toHaveBeenCalled();
  });

  describe('no-vision warning', () => {
    const textOnly = {
      id: 'm-text',
      name: 'deepseek-chat',
      display_name: 'DeepSeek',
      description: '',
      tool_support: true,
      vision_support: false,
    };
    const vision = { id: 'm-vision', name: 'gpt-5.1', display_name: 'GPT-5.1', description: '', tool_support: true, vision_support: true };
    const image = { file: new File(['x'], 'cat.png', { type: 'image/png' }), isUploading: false };
    const text = { file: new File(['x'], 'notes.txt', { type: 'text/plain' }), isUploading: false };

    const chips = (modelId: string, attachments: unknown[]): HTMLElement[] => {
      fixture.componentRef.setInput('models', [textOnly, vision]);
      fixture.componentRef.setInput('selectedModelId', modelId);
      fixture.componentRef.setInput('attachments', attachments);
      fixture.detectChanges();
      return Array.from(fixture.nativeElement.querySelectorAll('.composer__attachment'));
    };
    const isNoVision = (chip: HTMLElement) => chip.classList.contains('composer__attachment--no-vision');

    it('marks the image chip itself on a text-only model, with no separate warning chip', () => {
      const [imageChip, textChip] = chips('m-text', [image, text]);

      expect(isNoVision(imageChip)).toBe(true);
      expect(imageChip.querySelector('ui-eye-off-icon')).toBeTruthy();
      expect(imageChip.firstElementChild?.tagName.toLowerCase()).toBe('ui-eye-off-icon');
      expect(imageChip.getAttribute('tabindex')).toBe('0');
      expect(isNoVision(textChip)).toBe(false);
      expect(textChip.querySelector('ui-eye-off-icon')).toBeNull();
      expect(fixture.nativeElement.textContent).not.toContain('Images not supported');
    });

    it('explains itself in a tooltip on hover or focus', () => {
      const [imageChip] = chips('m-text', [image]);

      imageChip.dispatchEvent(new Event('focus'));
      const describedBy = imageChip.getAttribute('aria-describedby');
      expect(describedBy).toBeTruthy();
      expect(document.getElementById(describedBy!)?.textContent).toContain("This model can't see images.");
    });

    it('leaves chips plain for vision models', () => {
      const [imageChip] = chips('m-vision', [image]);
      expect(isNoVision(imageChip)).toBe(false);
      expect(imageChip.querySelector('ui-eye-off-icon')).toBeNull();
    });
  });

  describe('image chip preview', () => {
    const image = { file: new File(['x'], 'cat.png', { type: 'image/png' }), isUploading: false, clientKey: 'k-img' };
    const uploaded = {
      attachment: { id: 'att-1', user_id: 'u', name: 'dog.png', file_type: 'image/png', created_at: '' },
      isUploading: false,
      clientKey: 'k-up',
    };
    const text = { file: new File(['x'], 'notes.txt', { type: 'text/plain' }), isUploading: false, clientKey: 'k-txt' };
    const originalCreate = URL.createObjectURL;
    const originalRevoke = URL.revokeObjectURL;
    let revoke: ReturnType<typeof vi.fn>;

    beforeEach(() => {
      revoke = vi.fn();
      URL.createObjectURL = vi.fn(() => 'blob:cat');
      URL.revokeObjectURL = revoke as unknown as typeof URL.revokeObjectURL;
      fixture.componentRef.setInput('attachments', [image, uploaded, text]);
      fixture.detectChanges();
    });

    afterEach(() => {
      URL.createObjectURL = originalCreate;
      URL.revokeObjectURL = originalRevoke;
    });

    const chip = (i: number): HTMLElement => fixture.nativeElement.querySelectorAll('.composer__attachment')[i];
    const preview = (): HTMLElement | null => fixture.nativeElement.querySelector('app-attachment-preview');
    const pointer = (type: string, pointerType: string): Event => Object.assign(new MouseEvent(type, { bubbles: true }), { pointerType });

    it('makes image chips focusable with an accessible name, and leaves non-images alone', () => {
      expect(chip(0).getAttribute('tabindex')).toBe('0');
      expect(chip(0).getAttribute('role')).toBe('group');
      expect(chip(0).getAttribute('aria-label')).toBe('Image attachment cat.png');
      expect(chip(2).hasAttribute('tabindex')).toBe(false);
      expect(preview()).toBeNull();
    });

    it('shows the picked file on mouse hover and hides it on leave', () => {
      chip(0).dispatchEvent(pointer('pointerenter', 'mouse'));
      fixture.detectChanges();

      const popover = preview()!;
      expect(popover).toBeTruthy();
      expect(popover.getAttribute('role')).toBe('tooltip');
      expect(popover.id).toMatch(/^composer-attachment-preview-\d+$/);
      expect(chip(0).getAttribute('aria-details')).toBe(popover.id);
      const img = popover.querySelector('img') as HTMLImageElement;
      expect(img.getAttribute('alt')).toBe('Preview of cat.png');
      expect(img.getAttribute('src')).toBe('blob:cat');

      chip(0).dispatchEvent(pointer('pointerleave', 'mouse'));
      fixture.detectChanges();
      expect(preview()).toBeNull();
      expect(revoke).toHaveBeenCalledWith('blob:cat');
    });

    it('uses the server thumbnail for an uploaded attachment with no local file', () => {
      chip(1).dispatchEvent(pointer('pointerenter', 'mouse'));
      fixture.detectChanges();

      expect(preview()).toBeTruthy();
      expect(imageGallery.getImageUrl).toHaveBeenCalledWith('att-1', 'thumbnail');
    });

    it('opens on keyboard focus and closes on blur or Escape', () => {
      // jsdom doesn't track focus-visible; a keyboard focus is what makes it match.
      vi.spyOn(chip(0), 'matches').mockReturnValue(true);
      chip(0).dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      fixture.detectChanges();
      expect(preview()).toBeTruthy();

      chip(0).dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
      fixture.detectChanges();
      expect(preview()).toBeNull();

      chip(0).dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      fixture.detectChanges();
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      fixture.detectChanges();
      expect(preview()).toBeNull();

      // Enter brings it back for a chip that still has focus.
      chip(0).dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      fixture.detectChanges();
      expect(preview()).toBeTruthy();
    });

    it('does not open on the focus that a tap causes (the tap itself toggles)', () => {
      vi.spyOn(chip(0), 'matches').mockReturnValue(false);
      chip(0).dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      fixture.detectChanges();
      expect(preview()).toBeNull();
    });

    it('toggles on tap where there is no hover, and a tap elsewhere closes it', () => {
      chip(0).dispatchEvent(pointer('click', 'touch'));
      fixture.detectChanges();
      expect(preview()).toBeTruthy();

      chip(0).dispatchEvent(pointer('click', 'touch'));
      fixture.detectChanges();
      expect(preview()).toBeNull();

      chip(0).dispatchEvent(pointer('click', 'touch'));
      fixture.detectChanges();
      document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }));
      fixture.detectChanges();
      expect(preview()).toBeNull();
    });

    it('does not treat a tap on the remove button as a preview toggle', () => {
      const removed = vi.fn();
      fixture.componentInstance.attachmentRemoved.subscribe(removed);
      (chip(0).querySelector('.composer__attachment-remove') as HTMLElement).dispatchEvent(pointer('click', 'touch'));
      fixture.detectChanges();

      expect(removed).toHaveBeenCalledWith('k-img');
      expect(preview()).toBeNull();
    });

    it('keeps the preview inside the viewport', () => {
      vi.spyOn(chip(0), 'getBoundingClientRect').mockReturnValue({
        left: window.innerWidth - 20,
        right: window.innerWidth,
        top: 400,
        bottom: 424,
        width: 20,
        height: 24,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      });
      chip(0).dispatchEvent(pointer('pointerenter', 'mouse'));
      fixture.detectChanges();

      const popover = preview()!;
      const left = parseFloat(popover.style.left);
      const width = parseFloat(popover.style.width);
      expect(left).toBeGreaterThanOrEqual(0);
      expect(left + width).toBeLessThanOrEqual(window.innerWidth);
      expect(parseFloat(popover.style.top)).toBeLessThan(400); // above the chip
    });
  });

  it('shows stop button while generating', () => {
    fixture.componentRef.setInput('isGenerating', true);
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.composer__stop')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('.composer__send')).toBeFalsy();
  });

  it('emits stop when stop button is clicked', () => {
    fixture.componentRef.setInput('isGenerating', true);
    fixture.detectChanges();
    const stopSpy = vi.fn().mockName('stop');
    fixture.componentInstance.stop.subscribe(stopSpy);

    const button = fixture.nativeElement.querySelector('.composer__stop') as HTMLButtonElement;
    button.click();

    expect(stopSpy).toHaveBeenCalled();
  });

  describe('composing while a reply is in flight', () => {
    const textarea = (): HTMLTextAreaElement => fixture.nativeElement.querySelector('#chat-composer-input');
    const type = (value: string): void => {
      textarea().value = value;
      textarea().dispatchEvent(new Event('input'));
      fixture.detectChanges();
    };

    beforeEach(() => {
      fixture.componentRef.setInput('draft', '');
      fixture.componentRef.setInput('busy', true);
      fixture.componentRef.setInput('isGenerating', true);
      fixture.detectChanges();
    });

    it('says why it is busy when told, and nothing otherwise', () => {
      expect(fixture.nativeElement.querySelector('.composer__busy-notice')).toBeNull();
      fixture.componentRef.setInput('busyNotice', 'A job is replying in this thread.');
      fixture.detectChanges();
      const notice: HTMLElement = fixture.nativeElement.querySelector('.composer__busy-notice');
      expect(notice.textContent).toContain('A job is replying in this thread.');
      expect(notice.getAttribute('role')).toBe('status');
      expect(fixture.nativeElement.querySelector('.composer__stop')).not.toBeNull();
    });

    it('keeps the textarea focusable and editable', () => {
      expect(textarea().disabled).toBe(false);
      textarea().focus();
      expect(document.activeElement).toBe(textarea());

      type('next question');
      expect(fixture.componentInstance.draft()).toBe('next question');
      type('');
      expect(fixture.componentInstance.draft()).toBe('');
    });

    it('lets text be pasted without treating it as an attachment', () => {
      const files = vi.fn().mockName('filesSelected');
      fixture.componentInstance.filesSelected.subscribe(files);
      const event = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
      Object.defineProperty(event, 'clipboardData', {
        value: { items: [{ kind: 'string', type: 'text/plain', getAsFile: () => null }] },
      });

      textarea().dispatchEvent(event);

      expect(event.defaultPrevented).toBe(false);
      expect(files).not.toHaveBeenCalled();
    });

    it('does not send on Enter, submit or slash-only drafts until the reply finishes', () => {
      const send = vi.fn().mockName('send');
      fixture.componentInstance.send.subscribe(send);
      type('next question');

      const enter = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true });
      textarea().dispatchEvent(enter);
      fixture.nativeElement.querySelector('form.composer').dispatchEvent(new Event('submit', { cancelable: true }));

      expect(enter.defaultPrevented).toBe(true);
      expect(send).not.toHaveBeenCalled();
      expect(fixture.componentInstance.draft()).toBe('next question');

      type('/mode');
      expect(fixture.componentInstance.slashOpen()).toBe(false);
      textarea().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }));
      expect(fixture.componentInstance.modePickerOpen()).toBe(false);
      expect(fixture.componentInstance.draft()).toBe('/mode');
    });

    it('keeps the other composer controls locked', () => {
      const plus = fixture.nativeElement.querySelector('button[aria-label="Open chat options"]') as HTMLButtonElement;
      expect(plus.disabled).toBe(true);
    });

    it('sends the kept draft once the reply finishes', () => {
      const send = vi.fn().mockName('send');
      fixture.componentInstance.send.subscribe(send);
      type('next question');

      fixture.componentRef.setInput('busy', false);
      fixture.componentRef.setInput('isGenerating', false);
      fixture.detectChanges();

      const button = fixture.nativeElement.querySelector('.composer__send') as HTMLButtonElement;
      expect(button.disabled).toBe(false);
      expect(textarea().value).toBe('next question');
      textarea().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }));
      expect(send).toHaveBeenCalledExactlyOnceWith('next question');
    });

    it('sends a follow-up to the running turn when it can be steered', () => {
      const send = vi.fn().mockName('send');
      fixture.componentInstance.send.subscribe(send);
      fixture.componentRef.setInput('canSteer', true);
      type('also check the logs');

      expect(fixture.nativeElement.querySelector('[data-testid=composer-steer-notice]')).not.toBeNull();
      expect(fixture.nativeElement.querySelector('.composer__stop')).not.toBeNull();
      const enter = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true });
      textarea().dispatchEvent(enter);
      expect(send).toHaveBeenCalledExactlyOnceWith('also check the logs');

      send.mockClear();
      type('/mode');
      textarea().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }));
      expect(send).not.toHaveBeenCalled();
    });

    it('holds a follow-up while files are attached', () => {
      fixture.componentRef.setInput('canSteer', true);
      fixture.componentRef.setInput('attachments', [{ id: 'f1', name: 'a.png', isUploading: false } as never]);
      type('see attached');
      expect(fixture.componentInstance.steering()).toBe(false);
      expect(fixture.nativeElement.querySelector('[data-testid=composer-steer-send]')).toBeNull();
    });

    it('keeps the send button disabled while busy even when the stop button is not shown', () => {
      fixture.componentRef.setInput('isGenerating', false);
      type('next question');

      const button = fixture.nativeElement.querySelector('.composer__send') as HTMLButtonElement;
      expect(button.disabled).toBe(true);
    });
  });

  it('blocks send when draft exceeds hard limit', () => {
    const sendSpy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(sendSpy);
    fixture.componentRef.setInput('draft', 'x'.repeat(TEXT_LIMIT_HARD_MAX + 1));
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(sendSpy).not.toHaveBeenCalled();
    expect(fixture.nativeElement.textContent).toContain('Message exceeds the');
  });

  it('warns before sending near-limit drafts and sends after confirmation', () => {
    const sendSpy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(sendSpy);
    fixture.componentRef.setInput('draft', 'x'.repeat(TEXT_LIMIT_WARNING_THRESHOLD));
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(sendSpy).not.toHaveBeenCalled();
    expect(fixture.componentInstance.limitWarningOpen()).toBe(true);

    fixture.componentInstance.confirmLimitWarningAndSend();
    expect(sendSpy).toHaveBeenCalledWith('x'.repeat(TEXT_LIMIT_WARNING_THRESHOLD));
  });

  it('opens slash commands when input starts with slash', () => {
    const event = { target: { value: '/rit' } } as unknown as Event;

    fixture.componentInstance.onInput(event);

    expect(fixture.componentInstance.slashOpen()).toBe(true);
    expect(fixture.componentInstance.filteredCommands().map(c => c.id)).toEqual(['skill']);
  });

  it('opens skill picker from plus menu and loads rituals', () => {
    const plus = fixture.nativeElement.querySelector('.composer__plus') as HTMLButtonElement;
    plus.click();
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Skill');

    const menuButtons = fixture.nativeElement.querySelectorAll('.composer__plus-menu button');
    const skill = Array.from(menuButtons).find(
      (b): b is HTMLButtonElement => b instanceof HTMLButtonElement && !!b.textContent?.includes('Skill'),
    );
    expect(skill).toBeTruthy();
    skill!.click();
    fixture.detectChanges();

    expect(fixture.componentInstance.skillPickerOpen()).toBe(true);
    expect(fixture.componentInstance.plusOpen()).toBe(false);
    expect(ritualService.getAvailableRituals).toHaveBeenCalledWith('chat-1', 1, 100);
  });

  it('closes plus and slash menus when clicking outside the composer', () => {
    fixture.componentInstance.plusOpen.set(true);
    fixture.componentInstance.slashOpen.set(true);
    fixture.detectChanges();

    document.body.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    fixture.detectChanges();

    expect(fixture.componentInstance.plusOpen()).toBe(false);
    expect(fixture.componentInstance.slashOpen()).toBe(false);
  });

  it('closes the thread settings popover on clicks in the textarea or on the model picker (#398)', () => {
    const host = fixture.nativeElement as HTMLElement;
    document.body.appendChild(host);
    fixture.detectChanges();
    const panel = () => host.querySelector('.turn-settings__panel');
    const openPanel = () => {
      host.querySelector<HTMLButtonElement>('.turn-settings__trigger')!.click();
      fixture.detectChanges();
      expect(panel()).not.toBeNull();
    };

    openPanel();
    host.querySelector<HTMLTextAreaElement>('#chat-composer-input')!.click();
    fixture.detectChanges();
    expect(panel()).toBeNull();

    openPanel();
    host.querySelector<HTMLButtonElement>('.model-picker__trigger')!.click();
    fixture.detectChanges();
    expect(panel()).toBeNull();
    host.remove();
  });

  it('closes an open submenu when plus is clicked without reopening the plus menu', () => {
    fixture.componentInstance.openEmojiPicker();
    fixture.detectChanges();
    expect(fixture.componentInstance.emojiOpen()).toBe(true);

    const plus = fixture.nativeElement.querySelector('.composer__plus') as HTMLButtonElement;
    plus.click();
    fixture.detectChanges();

    expect(fixture.componentInstance.emojiOpen()).toBe(false);
    expect(fixture.componentInstance.plusOpen()).toBe(false);
  });

  it('opens emoji picker when a slash command row is clicked', () => {
    fixture.componentInstance.onInput({ target: { value: '/emoji' } } as unknown as Event);
    fixture.detectChanges();

    const slashRow = fixture.nativeElement.querySelector('.slash-menu__row') as HTMLButtonElement;
    expect(slashRow).toBeTruthy();
    slashRow.click();
    fixture.detectChanges();

    expect(fixture.componentInstance.emojiOpen()).toBe(true);
    expect(fixture.componentInstance.draft()).toBe('');
  });

  it('runs a slash-only draft on Enter instead of sending', () => {
    const sendSpy = vi.fn().mockName('send');
    fixture.componentInstance.send.subscribe(sendSpy);
    fixture.componentInstance.onInput({ target: { value: '/emoji' } } as unknown as Event);
    fixture.detectChanges();

    fixture.componentInstance.onKeydown(new KeyboardEvent('keydown', { key: 'Enter' }));

    expect(sendSpy).not.toHaveBeenCalled();
    expect(fixture.componentInstance.emojiOpen()).toBe(true);
    expect(fixture.componentInstance.draft()).toBe('');
  });

  it('emits attachmentRemoved with a stable key when dismiss is clicked', () => {
    const removed = vi.fn().mockName('attachmentRemoved');
    fixture.componentRef.setInput('attachments', [
      {
        clientKey: 'pending-1',
        file: new File(['x'], 'notes.txt', { type: 'text/plain' }),
        isUploading: false,
      },
    ]);
    fixture.componentInstance.attachmentRemoved.subscribe(removed);
    fixture.detectChanges();

    const removeBtn = fixture.nativeElement.querySelector('.composer__attachment-remove') as HTMLButtonElement;
    removeBtn.click();

    expect(removed).toHaveBeenCalledWith('pending-1');
  });

  it('loads gallery images when Add from gallery is chosen', () => {
    const plus = fixture.nativeElement.querySelector('.composer__plus') as HTMLButtonElement;
    plus.click();
    fixture.detectChanges();

    const galleryBtn = Array.from(fixture.nativeElement.querySelectorAll('.composer__plus-menu button')).find(
      (b): b is HTMLButtonElement => b instanceof HTMLButtonElement && !!b.textContent?.includes('Add from gallery'),
    );
    expect(galleryBtn).toBeTruthy();
    galleryBtn!.click();
    fixture.detectChanges();

    expect(imageGallery.listImages).toHaveBeenCalledWith(1, 30, { kind: 'all' });
    expect(fixture.componentInstance.galleryOpen()).toBe(true);
  });

  it('pages through the gallery, and says why a file could not be added', () => {
    const files = Array.from({ length: 31 }, (_, i) => ({ id: `f-${i}`, name: `file-${i}.png`, file_type: 'image/png' }) as FileAttachment);
    imageGallery.listImages.mockImplementation((page = 1, limit = 30) =>
      of({ results: files.slice((page - 1) * limit, page * limit), total_count: files.length, page }),
    );
    const host = fixture.nativeElement as HTMLElement;
    fixture.componentInstance.openGalleryPicker();
    fixture.detectChanges();
    expect(host.querySelectorAll('.composer__gallery-thumb')).toHaveLength(30);

    const more = Array.from(host.querySelectorAll('button')).find(b => b.textContent?.trim() === 'Load more');
    more!.click();
    fixture.detectChanges();
    expect(host.querySelectorAll('.composer__gallery-thumb')).toHaveLength(31);

    imageGallery.referenceImage.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 500 })));
    fixture.componentInstance.selectGalleryImage(files[30]);
    fixture.detectChanges();
    expect(fixture.componentInstance.galleryOpen()).toBe(true);
    expect(host.querySelector('.composer__gallery-popover [role="alert"]')?.textContent).toContain('Could not add file-30.png.');
  });

  it('toggles composer expand state when the resizer is clicked', () => {
    const resizer = fixture.nativeElement.querySelector('.composer__resizer') as HTMLButtonElement;
    expect(resizer).toBeTruthy();
    expect(fixture.componentInstance.inputExpanded()).toBe(false);
    expect(resizer.classList.contains('composer__resizer--active')).toBe(false);

    fixture.componentInstance.onResizerMouseDown(new MouseEvent('mousedown', { clientY: 100 }));
    document.dispatchEvent(new MouseEvent('mouseup'));
    fixture.detectChanges();

    expect(fixture.componentInstance.inputExpanded()).toBe(true);
    expect(resizer.classList.contains('composer__resizer--active')).toBe(true);

    fixture.componentInstance.onResizerMouseDown(new MouseEvent('mousedown', { clientY: 100 }));
    document.dispatchEvent(new MouseEvent('mouseup'));
    fixture.detectChanges();

    expect(fixture.componentInstance.inputExpanded()).toBe(false);
    expect(resizer.classList.contains('composer__resizer--active')).toBe(false);
  });

  it('sets manual height when the resizer is dragged', () => {
    const wrap = fixture.nativeElement.querySelector('.composer__unified-wrap') as HTMLElement;
    Object.defineProperty(wrap, 'offsetHeight', { value: 100, configurable: true });

    fixture.componentInstance.onResizerMouseDown(new MouseEvent('mousedown', { clientY: 200 }));
    document.dispatchEvent(new MouseEvent('mousemove', { clientY: 180 }));
    document.dispatchEvent(new MouseEvent('mouseup'));
    fixture.detectChanges();

    expect(fixture.componentInstance.inputManualHeight()).toBe(120);
    expect(wrap.style.height).toBe('120px');
  });

  it('removes resize drag listeners on destroy', () => {
    const wrap = fixture.nativeElement.querySelector('.composer__unified-wrap') as HTMLElement;
    Object.defineProperty(wrap, 'offsetHeight', { value: 100, configurable: true });

    fixture.componentInstance.onResizerMouseDown(new MouseEvent('mousedown', { clientY: 200 }));
    document.dispatchEvent(new MouseEvent('mousemove', { clientY: 180 }));

    const setSpy = vi.spyOn(fixture.componentInstance.inputManualHeight, 'set');
    fixture.destroy();
    setSpy.mockClear();

    document.dispatchEvent(new MouseEvent('mousemove', { clientY: 160 }));
    expect(setSpy).not.toHaveBeenCalled();
  });

  it('shows auto mode label with current effective mode in plus menu', () => {
    fixture.componentRef.setInput('isAutoMood', true);
    fixture.componentRef.setInput('activeMoodId', 'mode-writing');
    fixture.detectChanges();

    expect(fixture.componentInstance.modeMenuLabel()).toBe('Mode · Auto (Writing)');
    expect(moodService.listMoods).toHaveBeenCalled();
  });

  // what-iff#764: the turn settings depend on the active mode, looked up in this list.
  describe('keeping the active mode current', () => {
    const research: Mood = { ...TEST_MODES[0], id: 'mode-research', name: 'Research', agent_loop: 'advanced' };
    const listed = (modes: Mood[]) => of({ results: modes, total_count: modes.length, page: 1 });

    it('reloads the modes once when the active mode is not among them', () => {
      const emitted: (Mood | null)[] = [];
      fixture.componentInstance.activeModeChange.subscribe(mode => emitted.push(mode));
      const before = moodService.listMoods.mock.calls.length;
      moodService.listMoods.mockReturnValue(listed([...TEST_MODES, research]));

      fixture.componentRef.setInput('activeMoodId', 'mode-research');
      fixture.detectChanges();

      expect(moodService.listMoods.mock.calls.length).toBe(before + 1);
      expect(fixture.componentInstance.activeMode()?.agent_loop).toBe('advanced');
      expect(emitted.at(-1)?.id).toBe('mode-research');
    });

    it('does not keep reloading for an active mode the list never has', () => {
      const before = moodService.listMoods.mock.calls.length;
      fixture.componentRef.setInput('activeMoodId', 'mode-gone');
      fixture.detectChanges();
      fixture.detectChanges();

      expect(moodService.listMoods.mock.calls.length).toBe(before + 1);
      expect(fixture.componentInstance.activeMode()).toBeNull();
    });

    it('reloads the modes when a turn ends with a mode active, so an edited mode is current', () => {
      fixture.componentRef.setInput('activeMoodId', 'mode-writing');
      fixture.componentRef.setInput('isGenerating', true);
      fixture.detectChanges();
      const before = moodService.listMoods.mock.calls.length;
      moodService.listMoods.mockReturnValue(listed([{ ...TEST_MODES[0], agent_loop: 'advanced' }, TEST_MODES[1]]));

      fixture.componentRef.setInput('isGenerating', false);
      fixture.detectChanges();

      expect(moodService.listMoods.mock.calls.length).toBe(before + 1);
      expect(fixture.componentInstance.activeMode()?.agent_loop).toBe('advanced');
    });

    it('does not reload when a turn ends without a mode', () => {
      fixture.componentRef.setInput('isGenerating', true);
      fixture.detectChanges();
      const before = moodService.listMoods.mock.calls.length;

      fixture.componentRef.setInput('isGenerating', false);
      fixture.detectChanges();

      expect(moodService.listMoods.mock.calls.length).toBe(before);
    });
  });

  it('shows locked mode label in plus menu', () => {
    fixture.componentRef.setInput('isAutoMood', false);
    fixture.componentRef.setInput('activeMoodId', 'mode-review');
    fixture.detectChanges();

    expect(fixture.componentInstance.modeMenuLabel()).toBe('Mode · Code Review');
  });

  it('marks auto row selected and shows current badge on effective mode in popover', () => {
    fixture.componentRef.setInput('isAutoMood', true);
    fixture.componentRef.setInput('activeMoodId', 'mode-writing');
    fixture.detectChanges();

    fixture.componentInstance.openModePicker();
    fixture.detectChanges();

    const rows = Array.from(fixture.nativeElement.querySelectorAll('.composer__mode-popover .composer__skill-row')) as HTMLButtonElement[];
    const autoRow = rows[0];
    const writingRow = rows.find(row => {
      const name = row.querySelector('.composer__skill-name');
      return name?.textContent?.trim() === 'Writing';
    });

    expect(autoRow?.classList.contains('composer__skill-row--selected')).toBe(true);
    expect(autoRow?.getAttribute('aria-selected')).toBe('true');
    expect(autoRow?.textContent).toContain('now Writing');
    expect(writingRow?.classList.contains('composer__skill-row--selected')).toBe(false);
    expect(writingRow?.textContent).toContain('Current');
  });

  it('marks locked mode row selected in popover', () => {
    fixture.componentRef.setInput('isAutoMood', false);
    fixture.componentRef.setInput('activeMoodId', 'mode-review');
    fixture.detectChanges();

    fixture.componentInstance.openModePicker();
    fixture.detectChanges();

    const rows = Array.from(fixture.nativeElement.querySelectorAll('.composer__mode-popover .composer__skill-row')) as HTMLButtonElement[];
    const autoRow = rows[0];
    const reviewRow = rows.find(row => {
      const name = row.querySelector('.composer__skill-name');
      return name?.textContent?.trim() === 'Code Review';
    });

    expect(autoRow?.classList.contains('composer__skill-row--selected')).toBe(false);
    expect(autoRow?.getAttribute('aria-selected')).toBe('false');
    expect(reviewRow?.classList.contains('composer__skill-row--selected')).toBe(true);
    expect(reviewRow?.getAttribute('aria-selected')).toBe('true');
  });
  it('renders attached threads as chips and forwards remove/clear', () => {
    fixture.componentRef.setInput('threadReferences', [{ id: 't-A', user_id: 'u-1', name: 'Thread A', created_at: '', updated_at: '' }]);
    fixture.detectChanges();
    const root: HTMLElement = fixture.nativeElement;
    const removed = vi.fn().mockName('threadReferenceRemoved');
    const cleared = vi.fn().mockName('threadReferencesCleared');
    fixture.componentInstance.threadReferenceRemoved.subscribe(removed);
    fixture.componentInstance.threadReferencesCleared.subscribe(cleared);

    expect(root.querySelector('app-thread-ref-chips .composer__thread-refs-label')?.textContent).toContain('1 thread added');
    (root.querySelector('.composer__thread-chip-remove') as HTMLButtonElement).click();
    (root.querySelector('.composer__thread-refs-clear') as HTMLButtonElement).click();

    expect(removed).toHaveBeenCalledWith('t-A');
    expect(cleared).toHaveBeenCalled();
  });

  it('shows one popover at a time, whichever was open before', () => {
    const composer = fixture.componentInstance;
    const pickers = {
      '.composer__emoji-popover': () => composer.openEmojiPicker(),
      '.composer__skill-popover': () => composer.openSkillPicker(),
      '.composer__thread-popover': () => composer.openThreadPicker(),
      '.composer__mode-popover': () => composer.openModePicker(),
      '.composer__gallery-popover': () => composer.openGalleryPicker(),
    };
    const before = {
      ...pickers,
      '.composer__plus-menu': () => composer.plusOpen.set(true),
      '.slash-menu': () => composer.slashOpen.set(true),
    };
    const shown = () => Object.keys(before).filter(selector => fixture.nativeElement.querySelector(selector));
    for (const [first, openFirst] of Object.entries(before)) {
      for (const [next, openNext] of Object.entries(pickers)) {
        openFirst();
        openNext();
        fixture.detectChanges();
        expect(shown(), `${next} opened after ${first}`).toEqual([next]);
      }
    }

    composer.openEmojiPicker();
    composer.togglePlusMenu();
    composer.slashOpen.set(true);
    composer.togglePlusMenu();
    fixture.detectChanges();
    expect(shown(), 'the + menu opened after the slash menu').toEqual(['.composer__plus-menu']);
  });

  describe('thread picker', () => {
    const options = [
      { id: 'active', user_id: 'u', name: 'Active chat', created_at: '', updated_at: '' },
      { id: 't-1', user_id: 'u', name: 'Travel Planning', is_favorite: true, created_at: '', updated_at: '' },
      { id: 't-2', user_id: 'u', name: 'Cooking', created_at: '', updated_at: '' },
    ];
    const popover = () => fixture.nativeElement.querySelector('.composer__thread-popover') as HTMLElement | null;

    beforeEach(() => {
      fixture.componentRef.setInput('chatId', 'active');
      fixture.componentRef.setInput('threadOptions', options);
      fixture.detectChanges();
    });

    it('renders inside the composer body so it matches the composer width', () => {
      fixture.componentInstance.openThreadPicker();
      fixture.detectChanges();

      const host = fixture.nativeElement.querySelector('app-thread-picker-popover') as HTMLElement;
      expect(host.parentElement?.classList.contains('composer__body')).toBe(true);
      expect(popover()).not.toBeNull();
    });

    it('passes the active chat and options through and forwards toggles', () => {
      const toggled = vi.fn().mockName('threadReferenceToggled');
      fixture.componentInstance.threadReferenceToggled.subscribe(toggled);
      fixture.componentInstance.openThreadPicker();
      fixture.detectChanges();
      const rows = fixture.nativeElement.querySelectorAll('.composer__thread-row') as NodeListOf<HTMLButtonElement>;

      expect([...rows].map(r => r.querySelector('.composer__thread-name')?.textContent?.trim())).toEqual(['Travel Planning', 'Cooking']);
      rows[0].click();

      expect(toggled).toHaveBeenCalledWith(options[1]);
    });

    it('Done closes the picker, keeps the selection and focuses the textarea', () => {
      const replaced = vi.fn().mockName('threadReferencesReplaced');
      fixture.componentInstance.threadReferencesReplaced.subscribe(replaced);
      fixture.componentInstance.openThreadPicker();
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.composer__thread-done') as HTMLButtonElement).click();
      fixture.detectChanges();

      expect(popover()).toBeNull();
      expect(replaced).not.toHaveBeenCalled();
      expect(document.activeElement).toBe(fixture.componentInstance.textareaRef()?.nativeElement);
    });

    it('Cancel and Escape restore the selection from when the picker opened', () => {
      const replaced = vi.fn().mockName('threadReferencesReplaced');
      fixture.componentInstance.threadReferencesReplaced.subscribe(replaced);
      fixture.componentRef.setInput('threadReferences', [options[2]]);
      fixture.componentInstance.openThreadPicker();
      fixture.detectChanges();

      fixture.componentRef.setInput('threadReferences', [options[2], options[1]]);
      fixture.detectChanges();
      (fixture.nativeElement.querySelector('.composer__thread-cancel') as HTMLButtonElement).click();
      fixture.detectChanges();

      expect(replaced).toHaveBeenLastCalledWith([options[2]]);
      expect(popover()).toBeNull();
      expect(document.activeElement).toBe(fixture.componentInstance.textareaRef()?.nativeElement);

      fixture.componentInstance.openThreadPicker();
      fixture.detectChanges();
      (fixture.nativeElement.querySelector('.composer__thread-search') as HTMLInputElement).dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
      );
      fixture.detectChanges();

      expect(replaced).toHaveBeenCalledTimes(2);
      expect(popover()).toBeNull();
    });

    it('opens from the /thread slash command', () => {
      fixture.componentInstance.runCommand({ id: 'thread', label: 'Thread' });
      fixture.detectChanges();

      expect(popover()).not.toBeNull();
    });
  });

  describe('thread drag and drop', () => {
    const dragEvent = (type: string, types: string[], data: Record<string, string> = {}): DragEvent => {
      const event = new Event(type, { bubbles: true, cancelable: true }) as DragEvent;
      Object.defineProperty(event, 'dataTransfer', {
        value: { types, getData: (key: string) => data[key] ?? '', files: [], dropEffect: 'none' },
      });
      return event;
    };

    beforeEach(() => {
      fixture.componentRef.setInput('chatId', 'active');
      fixture.componentRef.setInput('threadOptions', [
        { id: 't-1', user_id: 'u', name: 'Travel Planning', created_at: '', updated_at: '' },
        { id: 'active', user_id: 'u', name: 'Active chat', created_at: '', updated_at: '' },
      ]);
      fixture.detectChanges();
    });

    it('highlights the composer while a thread is dragged over it', () => {
      const form: HTMLElement = fixture.nativeElement.querySelector('form.composer');
      form.dispatchEvent(dragEvent('dragover', ['text/thread-id']));
      fixture.detectChanges();

      expect(form.classList.contains('composer--thread-drop')).toBe(true);
      expect(fixture.nativeElement.textContent).toContain('Drop to add thread');
      expect(fixture.componentInstance.isDragOver()).toBe(false);

      form.dispatchEvent(dragEvent('dragleave', ['text/thread-id']));
      fixture.detectChanges();
      expect(form.classList.contains('composer--thread-drop')).toBe(false);
    });

    it('emits a toggle when a thread is dropped, ignoring the active thread and unknown ids', () => {
      const toggled = vi.fn().mockName('threadReferenceToggled');
      fixture.componentInstance.threadReferenceToggled.subscribe(toggled);
      const form: HTMLElement = fixture.nativeElement.querySelector('form.composer');

      form.dispatchEvent(dragEvent('drop', ['text/thread-id'], { 'text/thread-id': 't-1' }));
      form.dispatchEvent(dragEvent('drop', ['text/thread-id'], { 'text/thread-id': 'active' }));
      form.dispatchEvent(dragEvent('drop', ['text/thread-id'], { 'text/thread-id': 'missing' }));

      expect(toggled).toHaveBeenCalledTimes(1);
      expect(toggled.mock.calls[0][0].id).toBe('t-1');
    });

    it('does not remove an already-attached thread on drop and shows a timed notice', () => {
      vi.useFakeTimers();
      try {
        const toggled = vi.fn().mockName('threadReferenceToggled');
        fixture.componentInstance.threadReferenceToggled.subscribe(toggled);
        fixture.componentRef.setInput('threadReferences', [
          { id: 't-1', user_id: 'u', name: 'Travel Planning', created_at: '', updated_at: '' },
        ]);
        fixture.detectChanges();
        const form: HTMLElement = fixture.nativeElement.querySelector('form.composer');

        form.dispatchEvent(dragEvent('drop', ['text/thread-id'], { 'text/thread-id': 't-1' }));
        fixture.detectChanges();

        expect(toggled).not.toHaveBeenCalled();
        expect(fixture.nativeElement.querySelector('.composer__thread-notice')?.textContent).toContain('Thread already added.');

        vi.advanceTimersByTime(2000);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.composer__thread-notice')).toBeNull();
      } finally {
        vi.useRealTimers();
      }
    });

    it('keeps the file drop path for non-thread drags', () => {
      const form: HTMLElement = fixture.nativeElement.querySelector('form.composer');
      form.dispatchEvent(dragEvent('dragover', ['Files']));

      expect(fixture.componentInstance.isDragOver()).toBe(true);
      expect(fixture.componentInstance.isThreadDragOver()).toBe(false);
    });
  });

  describe('file drag and drop', () => {
    const fileDrag = (type: string, opts: { files?: File[]; relatedTarget?: EventTarget | null } = {}): DragEvent => {
      const event = new Event(type, { bubbles: true, cancelable: true }) as DragEvent;
      Object.defineProperty(event, 'dataTransfer', {
        value: { types: ['Files'], getData: () => '', files: opts.files ?? [], dropEffect: 'none' },
      });
      Object.defineProperty(event, 'relatedTarget', { value: opts.relatedTarget ?? null });
      return event;
    };
    const form = (): HTMLElement => fixture.nativeElement.querySelector('form.composer');
    const textarea = (): HTMLTextAreaElement => fixture.nativeElement.querySelector('textarea');

    it("keeps the drop overlay while the pointer moves between the composer's own children", () => {
      textarea().dispatchEvent(fileDrag('dragover'));
      fixture.detectChanges();
      const overlay: HTMLElement = fixture.nativeElement.querySelector('.composer__drag');
      expect(overlay).not.toBeNull();

      // Leaving the textarea for the overlay (or any other child) is not leaving the composer.
      textarea().dispatchEvent(fileDrag('dragleave', { relatedTarget: overlay }));
      fixture.detectChanges();
      expect(fixture.componentInstance.isDragOver()).toBe(true);
      expect(fixture.nativeElement.querySelector('.composer__drag')).toBe(overlay);

      // Leaving to somewhere outside the composer ends the highlight.
      form().dispatchEvent(fileDrag('dragleave', { relatedTarget: document.body }));
      fixture.detectChanges();
      expect(fixture.componentInstance.isDragOver()).toBe(false);
      expect(fixture.nativeElement.querySelector('.composer__drag')).toBeNull();
    });

    it('clears the overlay when the drag leaves the window (no related target)', () => {
      form().dispatchEvent(fileDrag('dragover'));
      form().dispatchEvent(fileDrag('dragleave'));
      expect(fixture.componentInstance.isDragOver()).toBe(false);
    });

    it('never lets the overlay become the drag target itself', () => {
      form().dispatchEvent(fileDrag('dragover'));
      fixture.detectChanges();
      const overlay: HTMLElement = fixture.nativeElement.querySelector('.composer__drag');
      expect(getComputedStyle(overlay).pointerEvents).toBe('none');
    });

    it('attaches a file dropped on the focused textarea instead of letting the browser open it', () => {
      const emitted = vi.fn().mockName('filesSelected');
      fixture.componentInstance.filesSelected.subscribe(emitted);
      textarea().focus();
      const file = new File(['%PDF'], 'notes.pdf', { type: 'application/pdf' });

      textarea().dispatchEvent(fileDrag('dragover'));
      const over = fileDrag('dragover');
      textarea().dispatchEvent(over);
      const drop = fileDrag('drop', { files: [file] });
      textarea().dispatchEvent(drop);
      fixture.detectChanges();

      expect(over.defaultPrevented).toBe(true);
      expect(drop.defaultPrevented).toBe(true);
      expect(emitted).toHaveBeenCalledWith([file]);
      expect(fixture.nativeElement.querySelector('.composer__drag')).toBeNull();
    });
  });
});
