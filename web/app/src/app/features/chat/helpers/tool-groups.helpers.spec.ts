import { groupTools } from './tool-groups.helpers';

describe('groupTools', () => {
  it('orders sections, keeps the API order within one and puts unknown groups under Other', () => {
    const groups = groupTools([
      { name: 'shell_exec', description: '' },
      { name: 'web_search', description: '', group: 'activities' },
      { name: 'create_memory', description: '', group: 'memory' },
      { name: 'mystery', description: '', group: 'not-a-group' },
      { name: 'archive_memory', description: '', group: 'memory' },
    ]);
    expect(groups.map(g => g.key)).toEqual(['memory', 'activities', 'other']);
    expect(groups[0].tools.map(t => t.name)).toEqual(['create_memory', 'archive_memory']);
    expect(groups[2].tools.map(t => t.name)).toEqual(['shell_exec', 'mystery']);
  });

  it('leaves out empty sections', () => {
    expect(groupTools([])).toEqual([]);
  });
});
