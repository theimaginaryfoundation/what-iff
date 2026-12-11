import type { MockedObject } from "vitest";
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter, UrlTree } from '@angular/router';
import { Subject, firstValueFrom, isObservable, of, throwError } from 'rxjs';

import { personalitySetupGuard } from './personality-setup.guard';
import { PersonalityChange, PersonalityService } from '../services/personality.service';
import { StarterOnboardingService } from '../services/starter-onboarding.service';
import { OnboardingState } from '../models/starter-onboarding.model';

describe('personalitySetupGuard', () => {
    let personalityService: Pick<MockedObject<PersonalityService>, 'listPersonalities'>;
    let changes: Subject<PersonalityChange>;
    let onboarding: { load: ReturnType<typeof vi.fn> };

    beforeEach(() => {
        changes = new Subject<PersonalityChange>();
        personalityService = {
            listPersonalities: vi.fn().mockName("PersonalityService.listPersonalities"),
            changes$: changes.asObservable(),
        } as unknown as Pick<MockedObject<PersonalityService>, 'listPersonalities'>;

        onboarding = { load: vi.fn().mockReturnValue(of({ status: '', starter_personality_id: null } as OnboardingState)) };

        TestBed.configureTestingModule({
            providers: [
                provideZonelessChangeDetection(),
                provideRouter([]),
                { provide: PersonalityService, useValue: personalityService },
                { provide: StarterOnboardingService, useValue: onboarding },
            ],
        });
    });

    async function runGuard(url: string): Promise<boolean | UrlTree> {
        const result = TestBed.runInInjectionContext(() => personalitySetupGuard({} as any, { url } as any));
        if (result === true || result === false || result instanceof UrlTree) {
            return result;
        }
        if (isObservable(result)) {
            return firstValueFrom(result) as Promise<boolean | UrlTree>;
        }
        if (result instanceof Promise) {
            return result as Promise<boolean | UrlTree>;
        }
        return result as unknown as boolean | UrlTree;
    }

    it('allows personality routes without checking the API', async () => {
        const value = await runGuard('/personality');
        expect(value).toBe(true);
        expect(personalityService.listPersonalities).not.toHaveBeenCalled();
    });

    it('allows the experimental account restoration route without checking the API', async () => {
        const value = await runGuard('/experimental');
        expect(value).toBe(true);
        expect(personalityService.listPersonalities).not.toHaveBeenCalled();
    });

    it('lets a new account reach Tools, where remote sync brings its history in', async () => {
        const value = await runGuard('/integrations?tab=remote-sync');
        expect(value).toBe(true);
        expect(personalityService.listPersonalities).not.toHaveBeenCalled();
    });

    it('redirects to personalities when the user has none', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));

        const value = await runGuard('/chat');
        expect(value instanceof UrlTree).toBe(true);
        expect((value as UrlTree).toString()).toBe('/personality?setup=1');
    });

    it('sends a new account with onboarding pending to the starter chooser', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
        onboarding.load.mockReturnValue(of({
            status: 'pending',
            starter_personality_id: null,
            catalogue: { heading: 'What brings you here?', categories: [{ id: 'c', label: 'C', options: [] }] },
        } as OnboardingState));

        const value = await runGuard('/chat');
        expect((value as UrlTree).toString()).toBe('/welcome');
    });

    it('falls back to the wizard when onboarding is pending but there is no catalogue', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
        onboarding.load.mockReturnValue(of({ status: 'pending', starter_personality_id: null } as OnboardingState));

        const value = await runGuard('/chat');
        expect((value as UrlTree).toString()).toBe('/personality?setup=1');
    });

    it('sends a new account to the chooser, which offers a retry, when onboarding could not be read', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
        onboarding.load.mockReturnValue(of({ status: '', starter_personality_id: null, unreachable: true }));

        const value = await runGuard('/chat');
        expect((value as UrlTree).toString()).toBe('/welcome');
    });

    it('does not read onboarding once a personality exists', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [{ id: 'p-1' } as any], total_count: 1, page: 1 }));

        await runGuard('/chat');
        expect(onboarding.load).not.toHaveBeenCalled();
    });

    it('allows app routes when at least one personality exists', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [{ id: 'p-1' } as any], total_count: 1, page: 1 }));

        const value = await runGuard('/chat');
        expect(value).toBe(true);
    });

    it('lets later navigations through without asking the API again once a personality exists (#348)', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [{ id: 'p-1' } as any], total_count: 1, page: 1 }));

        await runGuard('/chat');
        const result = TestBed.runInInjectionContext(() => personalitySetupGuard({} as any, { url: '/gallery' } as any));

        expect(await firstValueFrom(result as any)).toBe(true);
        expect(personalityService.listPersonalities).toHaveBeenCalledTimes(1);
    });

    it('keeps checking while the user has no personality, and lets them in once they create one', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
        expect(await runGuard('/chat')).toBeInstanceOf(UrlTree);

        personalityService.listPersonalities.mockReturnValue(of({ results: [{ id: 'p-1' } as any], total_count: 1, page: 1 }));
        expect(await runGuard('/chat')).toBe(true);
        expect(personalityService.listPersonalities).toHaveBeenCalledTimes(2);
    });

    it('checks again after a personality is deleted, since it may have been the last one', async () => {
        personalityService.listPersonalities.mockReturnValue(of({ results: [{ id: 'p-1' } as any], total_count: 1, page: 1 }));
        await runGuard('/chat');

        changes.next({ kind: 'deleted', id: 'p-1' });
        personalityService.listPersonalities.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));

        const value = await runGuard('/chat');
        expect((value as UrlTree).toString()).toBe('/personality?setup=1');
        expect(personalityService.listPersonalities).toHaveBeenCalledTimes(2);
    });

    it('redirects when the personality API fails', async () => {
        personalityService.listPersonalities.mockReturnValue(throwError(() => new Error('network')));

        const value = await runGuard('/chat');
        expect(value instanceof UrlTree).toBe(true);
        expect((value as UrlTree).toString()).toBe('/personality?setup=1');
    });
});
