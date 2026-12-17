import { Ritual, RITUAL_SKILL_FIELD_DEFAULTS } from '../../../core/models/ritual.model';
import { toRitualRowVm } from './ritual-vm.helpers';

describe('ritual-vm.helpers', () => {
    const personalityMap = new Map<string, string>([
        ['p-1', 'Planner'],
        ['p-2', 'Creative'],
    ]);

    const ritual = (overrides: Partial<Ritual>): Ritual => ({
        ...RITUAL_SKILL_FIELD_DEFAULTS,
        id: 'r-1',
        name: 'Morning brief',
        description: 'Start the day',
        content: 'Summarize priorities',
        hotkeys: '',
        personality_id: null,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
        ...overrides,
    });

    it('maps ritual into row vm', () => {
        const vm = toRitualRowVm(ritual({ personality_id: 'p-1', hotkeys: 'ctrl+m' }), personalityMap);
        expect(vm.affinityLabel).toBe('Planner');
        expect(vm.hasHotkey).toBe(true);
    });
});
