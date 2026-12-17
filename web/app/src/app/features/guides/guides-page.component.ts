import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  ViewEncapsulation,
  afterNextRender,
  computed,
  effect,
  inject,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { DomSanitizer, SafeHtml, Title } from '@angular/platform-browser';
import { ActivatedRoute, Router, RouterLink, RouterLinkActive } from '@angular/router';
import { map } from 'rxjs/operators';

import { AuthService } from '../../core/services/auth.service';
import { ThemeService } from '../../core/services/theme.service';
import { ButtonComponent, EmptyStateComponent, SpinnerComponent } from '../../shared/ui';
import { GuideManifest, GuidesService } from './guides.service';

/**
 * The user guides: `/guides` lists them, `/guides/:slug` shows one.
 *
 * It sits outside the app layout and its sign-in guard on purpose. Guides open in a new tab, so
 * people can read beside the screen they are using, and a new tab does not share the session
 * (tokens live in sessionStorage). It also keeps them readable before a first personality exists.
 */
@Component({
  selector: 'app-guides-page',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  // The guide's own HTML is inserted as a string, so its styles cannot be scoped to this template.
  encapsulation: ViewEncapsulation.None,
  imports: [RouterLink, RouterLinkActive, ButtonComponent, EmptyStateComponent, SpinnerComponent],
  templateUrl: './guides-page.component.html',
  styleUrl: './guides-page.component.scss',
})
export class GuidesPageComponent {
  private readonly guidesService = inject(GuidesService);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);
  private readonly sanitizer = inject(DomSanitizer);
  private readonly titleService = inject(Title);
  private readonly document = inject(DOCUMENT);
  private readonly injector = inject(Injector);
  private readonly main = viewChild<ElementRef<HTMLElement>>('main');

  readonly slug = toSignal(this.route.paramMap.pipe(map(params => params.get('slug'))), { initialValue: null });
  private readonly fragment = toSignal(this.route.fragment, { initialValue: null });

  readonly manifest = signal<GuideManifest | null>(null);
  readonly failed = signal(false);
  readonly body = signal<{ slug: string; html: SafeHtml } | null>(null);
  /** A tab opened for a guide has no session; offering it the app would only lead to the sign-in page. */
  readonly signedIn = !!inject(AuthService).getAccessToken();
  /** The guide list on a small screen, where it is closed until asked for. */
  readonly menuOpen = signal(false);

  readonly sections = computed(() => {
    const manifest = this.manifest();
    return (manifest?.sections ?? []).map(section => ({
      ...section,
      guides: manifest!.guides.filter(g => g.section === section.id),
    }));
  });
  readonly guide = computed(() => this.manifest()?.guides.find(g => g.slug === this.slug()) ?? null);
  readonly missing = computed(() => !!this.manifest() && !!this.slug() && !this.guide());
  readonly previous = computed(() => this.neighbour(-1));
  readonly next = computed(() => this.neighbour(1));
  readonly html = computed(() => (this.body()?.slug === this.slug() ? this.body()!.html : null));

  constructor() {
    // Outside the app layout, nothing else starts the theme.
    inject(ThemeService);
    const originalTitle = this.titleService.getTitle();
    inject(DestroyRef).onDestroy(() => this.titleService.setTitle(originalTitle));

    void this.load();
    effect(() => {
      const manifest = this.manifest();
      const slug = this.slug();
      if (manifest) untracked(() => void this.show(manifest, slug));
    });
    // Once a guide is on the page, go to the heading the link named, or to the top.
    effect(() => {
      const anchor = this.fragment();
      const ready = this.slug() ? this.html() : this.manifest();
      if (ready) afterNextRender(() => this.scrollTo(anchor), { injector: this.injector });
    });
  }

  async load(): Promise<void> {
    this.failed.set(false);
    try {
      this.manifest.set(await this.guidesService.manifest());
    } catch {
      this.failed.set(true);
    }
  }

  retry(): void {
    const manifest = this.manifest();
    if (manifest) void this.show(manifest, this.slug());
    else void this.load();
  }

  /** Links inside a guide are plain HTML; keep the ones to other guides inside the app. */
  onContentClick(event: MouseEvent): void {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = (event.target as Element).closest('a');
    const href = link?.getAttribute('href');
    if (!href?.startsWith('/guides/')) return;
    event.preventDefault();
    // The same link twice is no navigation, but it should still scroll.
    if (href === this.router.url) this.scrollTo(this.fragment());
    else void this.router.navigateByUrl(href);
  }

  private async show(manifest: GuideManifest, slug: string | null): Promise<void> {
    this.menuOpen.set(false);
    this.failed.set(false);
    const guide = manifest.guides.find(g => g.slug === slug);
    this.titleService.setTitle(guide ? `${guide.title} | WhatIff Guides` : 'WhatIff Guides');
    if (!slug) return;
    if (!guide) {
      const redirect = manifest.redirects.find(r => r.from === slug);
      if (redirect) void this.router.navigate(['/guides', redirect.to], { fragment: redirect.anchor, replaceUrl: true });
      return;
    }
    if (this.body()?.slug === slug) return;
    try {
      const html = await this.guidesService.body(guide);
      // Built from this repository's Markdown and served with the app's own code, so it is as
      // trusted as a template. Angular's sanitizer would strip the ids its links depend on.
      if (this.slug() === slug) this.body.set({ slug, html: this.sanitizer.bypassSecurityTrustHtml(html) });
    } catch {
      if (this.slug() === slug) this.failed.set(true);
    }
  }

  private scrollTo(anchor: string | null): void {
    const main = this.main()?.nativeElement;
    if (!main) return;
    const target = anchor ? this.document.getElementById(anchor) : null;
    // Not scrollIntoView: it would scroll the page behind the header too, which nothing can undo.
    main.scrollTop = target ? main.scrollTop + target.getBoundingClientRect().top - main.getBoundingClientRect().top - 16 : 0;
  }

  private neighbour(offset: number) {
    const guides = this.manifest()?.guides ?? [];
    const index = guides.findIndex(g => g.slug === this.slug());
    return index < 0 ? null : (guides[index + offset] ?? null);
  }
}
