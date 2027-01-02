import { inject, isDevMode } from '@angular/core';
import { Router, Routes } from '@angular/router';
import { authGuard, guestGuard } from './core/guards/auth.guard';
import { personalitySetupGuard } from './core/guards/personality-setup.guard';
import { latestChatGuard } from './core/guards/latest-chat.guard';
import { confirmLeaveGuard } from './core/guards/confirm-leave.guard';
import { AppLayoutComponent } from './layout/app-layout.component';
import { privateChildRoutes } from './extensions/private-routes';
import { authChildRoutes } from './extensions/auth-routes';
import { defaultYear } from './features/year/year-dates';
import { unsavedWorkspaceGuard } from './features/file-workspace/unsaved-workspace.guard';
import { leaveSampleSpaceGuard } from './features/learning/leave-sample-space.guard';

export const routes: Routes = [
  {
    // The user guides: no sign-in and no app layout (see GuidesPageComponent).
    path: 'guides',
    children: [
      { path: '', loadComponent: () => import('./features/guides/guides-page.component').then(m => m.GuidesPageComponent) },
      { path: ':slug', loadComponent: () => import('./features/guides/guides-page.component').then(m => m.GuidesPageComponent) },
    ],
  },
  {
    path: 'auth',
    canActivate: [guestGuard],
    // Auth screens (local sign-in/registration), defined in the extensions
    // module and assigned as this route's children.
    children: authChildRoutes,
  },
  {
    // The restore screen of an account scheduled for deletion: outside the app layout, since a
    // locked account can load nothing else (core/interceptors/account-lock.interceptor.ts).
    path: 'account-deletion',
    canActivate: [authGuard],
    loadComponent: () => import('./features/account-deletion/pending-deletion-page.component').then(m => m.PendingDeletionPageComponent),
  },
  {
    // New-account onboarding (ADR 0x057): "what brings you here?" and a starter personality.
    // Outside the app layout, like the restore screen: there is nothing else to use yet.
    path: 'welcome',
    canActivate: [authGuard],
    loadComponent: () => import('./features/welcome/welcome-page.component').then(m => m.WelcomePageComponent),
  },
  {
    // Where a connector's provider sends people back to. No guard: the tab may have no session, and
    // the page then finishes the sign-in through the tab it was started in.
    path: 'connector-sign-in',
    loadComponent: () => import('./features/connector-sign-in/connector-sign-in-page.component').then(m => m.ConnectorSignInPageComponent),
  },
  // Dev builds only: opens the real app over sample data (see features/dev-preview).
  ...(isDevMode()
    ? [
        {
          path: 'thread-preview',
          canActivate: [() => import('./features/dev-preview/preview-backend').then(m => (m.startUiPreview(), false))],
          children: [],
        },
      ]
    : []),
  {
    path: '',
    component: AppLayoutComponent,
    canActivateChild: [authGuard, personalitySetupGuard],
    children: [
      {
        // Opening the app by its bare address continues the most recent thread (#626).
        path: '',
        redirectTo: 'chat/latest',
        pathMatch: 'full',
      },
      {
        // The learning center (ADR 0x068): tours over sample data.
        path: 'learn',
        canActivate: [leaveSampleSpaceGuard],
        loadComponent: () => import('./features/learning/learn-page/learn-page.component').then(m => m.LearnPageComponent),
      },
      {
        path: 'dashboard',
        loadComponent: () => import('./features/dashboard/dashboard.component').then(m => m.DashboardComponent),
      },
      {
        path: 'chat',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/chat/chat-page.component').then(m => m.ChatPageComponent),
            runGuardsAndResolvers: 'pathParamsOrQueryParamsChange',
            canDeactivate: [unsavedWorkspaceGuard],
          },
          { path: 'latest', canActivate: [latestChatGuard], children: [] },
          {
            path: ':id',
            loadComponent: () => import('./features/chat/chat-page.component').then(m => m.ChatPageComponent),
            runGuardsAndResolvers: 'pathParamsOrQueryParamsChange',
            canDeactivate: [unsavedWorkspaceGuard],
          },
        ],
      },
      {
        path: 'memories',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/memory/memories-page.component').then(m => m.MemoriesPageComponent),
          },
          {
            path: 'merge-history',
            redirectTo: () => inject(Router).createUrlTree(['/memories'], { queryParams: { tab: 'merge-history' } }),
            pathMatch: 'full',
          },
          {
            path: 'compaction-log',
            redirectTo: () => inject(Router).createUrlTree(['/memories'], { queryParams: { tab: 'compaction-log' } }),
            pathMatch: 'full',
          },
          {
            path: ':id',
            loadComponent: () => import('./features/memory/memory-detail-page.component').then(m => m.MemoryDetailPageComponent),
          },
        ],
      },
      {
        path: 'memory',
        redirectTo: '/memories',
        pathMatch: 'full',
      },
      {
        path: 'memory/:id',
        redirectTo: '/memories/:id',
      },
      {
        path: 'personality',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/personality/personalities-page.component').then(m => m.PersonalitiesPageComponent),
          },
          {
            // The old standalone getting-started page was superseded by the first-run welcome on
            // the personalities page; keep the URL working for any old links.
            path: 'getting-started',
            redirectTo: '',
            pathMatch: 'full',
          },
          {
            path: 'generate',
            loadComponent: () =>
              import('./features/personality/personality-generate/personality-generate.component').then(
                m => m.PersonalityGenerateComponent,
              ),
          },
          {
            path: ':id',
            loadComponent: () =>
              import('./features/personality/detail/personality-detail-page.component').then(m => m.PersonalityDetailPageComponent),
          },
        ],
      },
      {
        path: 'personalities',
        redirectTo: '/personality',
        pathMatch: 'full',
      },
      {
        path: 'skills',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/ritual/rituals-page.component').then(m => m.RitualsPageComponent),
          },
          // Skills are created in the list's editor; without this, ":id" would look for a skill called "new".
          {
            path: 'new',
            redirectTo: '/skills?create=1',
          },
          {
            path: ':id',
            loadComponent: () => import('./features/ritual/ritual-detail-page.component').then(m => m.RitualDetailPageComponent),
          },
        ],
      },
      {
        path: 'rituals',
        redirectTo: '/skills',
        pathMatch: 'full',
      },
      {
        path: 'rituals/:id',
        redirectTo: '/skills/:id',
      },
      {
        path: 'ritual',
        redirectTo: '/skills',
        pathMatch: 'full',
      },
      {
        path: 'ritual/:id',
        redirectTo: '/skills/:id',
      },
      {
        path: 'mode',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/mood/mood-list.component').then(m => m.MoodListComponent),
          },
          {
            path: ':id',
            loadComponent: () => import('./features/mood/mood-list.component').then(m => m.MoodListComponent),
          },
        ],
      },
      {
        path: 'agent-jobs',
        children: [
          {
            path: '',
            loadComponent: () => import('./features/agent-job/jobs-page.component').then(m => m.JobsPageComponent),
          },
          {
            path: ':id',
            loadComponent: () => import('./features/agent-job/job-detail-page.component').then(m => m.JobDetailPageComponent),
            canDeactivate: [confirmLeaveGuard],
          },
        ],
      },
      {
        path: 'profile',
        loadComponent: () => import('./features/profile/profile.component').then(m => m.ProfileComponent),
      },
      {
        // "Your year": the owner's year with their personalities.
        path: 'year',
        children: [
          { path: '', redirectTo: () => `/year/${defaultYear(new Date())}`, pathMatch: 'full' },
          { path: ':year', loadComponent: () => import('./features/year/year-page.component').then(m => m.YearPageComponent) },
        ],
      },
      // Privately-maintained routes (billing/subscription/usage, etc.) compose
      // in here from the overlay; empty in the open-source build.
      ...privateChildRoutes,
      {
        // Share links (ADR 0x051): every file the user has shared.
        path: 'shared-links',
        loadComponent: () => import('./features/sharing/shared-links-page.component').then(m => m.SharedLinksPageComponent),
      },
      {
        path: 'integrations',
        loadComponent: () => import('./features/integrations/integrations.component').then(m => m.IntegrationsComponent),
      },
      {
        path: 'gallery',
        loadComponent: () => import('./features/gallery/gallery-page.component').then(m => m.GalleryPageComponent),
        runGuardsAndResolvers: 'pathParamsOrQueryParamsChange',
        canDeactivate: [unsavedWorkspaceGuard],
      },
      {
        // Unified Import & Export ("your data") screen: account export + restore,
        // reachable from settings and the fresh-user empty state.
        path: 'data',
        loadComponent: () =>
          import('./features/data-portability/data-portability-page.component').then(m => m.DataPortabilityPageComponent),
      },
      {
        // Account export/import graduated from here to /data; keep the old
        // direct URL working for anyone who bookmarked it.
        path: 'experimental',
        redirectTo: '/data',
        pathMatch: 'full',
      },
      {
        path: 'image-gallery',
        redirectTo: '/gallery',
        pathMatch: 'full',
      },
    ],
  },
  {
    path: '**',
    redirectTo: '/chat',
  },
];
