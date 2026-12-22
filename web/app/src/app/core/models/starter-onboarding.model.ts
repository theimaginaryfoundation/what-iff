/** New-account onboarding (ADR 0x057): GET /onboarding and friends. */

export type OnboardingStatus = '' | 'pending' | 'chosen' | 'skipped';

/** A chip in the starter's first thread. */
export interface OnboardingStarter {
  label: string;
  prompt: string;
}

export interface OnboardingOption {
  id: string;
  name: string;
  tagline?: string;
  accent_color?: string;
  /** A picture the catalogue sets for the card. */
  avatar_url?: string;
  /** When avatar_url is empty, the starter's own portrait as a path on the API (prefix apiUrl). */
  avatar_path?: string;
  /** The starter comes without a portrait or pictures. */
  no_pictures?: boolean;
}

export interface OnboardingCategory {
  id: string;
  label: string;
  description?: string;
  emoji?: string;
  options: OnboardingOption[];
}

export interface OnboardingCatalogue {
  heading: string;
  subheading?: string;
  categories: OnboardingCategory[];
}

export interface OnboardingState {
  status: OnboardingStatus;
  option_id?: string;
  starter_personality_id: string | null;
  /** Present while pending (and the deployment has a catalogue). */
  catalogue?: OnboardingCatalogue;
  /** The chosen starter's chips; absent means the app's generic set. */
  starters?: OnboardingStarter[];
  /** Onboarding is over and the deployment still has a catalogue: the account may start over. */
  can_restart?: boolean;
}

export interface OnboardingChoice {
  personality_id: string;
  name: string;
  starters?: OnboardingStarter[];
}
