import { HttpErrorResponse } from '@angular/common/http';
import { JsonRpcMessage, McpAppBridge, McpAppBridgeDeps, isWebUrl, toolDefinition } from './mcp-app-bridge';

function setup(result: unknown = { content: [{ type: 'text', text: 'ok' }] }) {
  const posted: JsonRpcMessage[] = [];
  const deps: McpAppBridgeDeps = {
    callTool: vi.fn(async (name: string) => ({ content: [{ type: 'text', text: `ran ${name}` }] })),
    openLink: vi.fn(async () => true),
    proposeMessage: vi.fn(),
    updateModelContext: vi.fn(async () => ({})),
    resize: vi.fn(),
    post: m => posted.push(m),
  };
  const bridge = new McpAppBridge(deps, { theme: 'dark', toolName: 'show_chart', maxHeight: 800 }, { city: 'Oslo' }, result);
  return { bridge, deps, posted };
}

describe('McpAppBridge', () => {
  // The ext-apps SDK's App.connect() validates hostContext.toolInfo.tool as an MCP Tool and gives up
  // (blank view) when it has no object inputSchema; Tomorrow.io's app did exactly that.
  it('tells the view its tool as a valid MCP Tool, with an object inputSchema', async () => {
    const { bridge, posted } = setup();
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} });
    expect((posted[0].result as { hostContext: { toolInfo: unknown } }).hostContext.toolInfo).toEqual({
      tool: { name: 'show_chart', inputSchema: { type: 'object' } },
    });
  });

  it("passes on the connector's tool definition when it has one", async () => {
    const posted: JsonRpcMessage[] = [];
    const deps = {
      callTool: vi.fn(),
      openLink: vi.fn(),
      proposeMessage: vi.fn(),
      resize: vi.fn(),
      post: (m: JsonRpcMessage) => posted.push(m),
    };
    const tool = {
      name: 'show_chart',
      title: 'Show chart',
      description: 'Charts a series.',
      inputSchema: { type: 'object', properties: { series: { type: 'string' } } },
    };
    const bridge = new McpAppBridge(deps, { theme: 'dark', toolName: 'show_chart', maxHeight: 800, tool }, {}, undefined);
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} });
    expect((posted[0].result as { hostContext: { toolInfo: { tool: unknown } } }).hostContext.toolInfo.tool).toEqual(tool);
  });

  it('always types the tool schema as an object', () => {
    expect(toolDefinition('t', { name: 't', inputSchema: { properties: {} } }).inputSchema).toEqual({ properties: {}, type: 'object' });
    expect(toolDefinition('t', { name: 't', inputSchema: [] as unknown as Record<string, unknown> }).inputSchema).toEqual({
      type: 'object',
    });
    expect(toolDefinition('fallback').name).toBe('fallback');
  });

  it('initializes, then sends the tool input and result once', async () => {
    const { bridge, posted } = setup();
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} });
    expect(posted[0]).toMatchObject({
      id: 1,
      result: { protocolVersion: '2026-01-26', hostContext: { theme: 'dark', displayMode: 'inline' } },
    });
    expect(posted).toHaveLength(1);

    await bridge.handle({ jsonrpc: '2.0', method: 'ui/notifications/initialized' });
    expect(posted[1]).toEqual({ jsonrpc: '2.0', method: 'ui/notifications/tool-input', params: { arguments: { city: 'Oslo' } } });
    expect(posted[2]).toMatchObject({ method: 'ui/notifications/tool-result', params: { content: [{ type: 'text', text: 'ok' }] } });

    await bridge.handle({ jsonrpc: '2.0', method: 'ui/notifications/initialized' });
    expect(posted).toHaveLength(3);
  });

  it('offers the style variables, reports ready, and passes on a theme change once started', async () => {
    const { bridge, deps, posted } = setup();
    const ready = vi.fn();
    deps.ready = ready;
    bridge.setTheme('light', { '--color-text-primary': '#111' });
    expect(posted).toHaveLength(0);

    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} });
    expect(posted[0]).toMatchObject({
      result: { hostContext: { theme: 'light', styles: { variables: { '--color-text-primary': '#111' } } } },
    });

    await bridge.handle({ jsonrpc: '2.0', method: 'ui/notifications/initialized' });
    expect(ready).toHaveBeenCalledTimes(1);

    posted.length = 0;
    bridge.setTheme('dark', { '--color-text-primary': '#eee' });
    expect(posted).toEqual([
      {
        jsonrpc: '2.0',
        method: 'ui/notifications/host-context-changed',
        params: { theme: 'dark', styles: { variables: { '--color-text-primary': '#eee' } } },
      },
    ]);
  });

  it('proxies tools/call and reports failures as JSON-RPC errors', async () => {
    const { bridge, deps, posted } = setup();
    await bridge.handle({ jsonrpc: '2.0', id: 'a', method: 'tools/call', params: { name: 'refresh', arguments: { n: 1 } } });
    expect(deps.callTool).toHaveBeenCalledWith('refresh', { n: 1 });
    expect(posted[0]).toMatchObject({ id: 'a', result: { content: [{ text: 'ran refresh' }] } });

    (deps.callTool as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new HttpErrorResponse({ status: 403, error: { message: 'this tool cannot be called from an app' } }),
    );
    await bridge.handle({ jsonrpc: '2.0', id: 'b', method: 'tools/call', params: { name: 'delete_all' } });
    expect(posted[1]).toEqual({ jsonrpc: '2.0', id: 'b', error: { code: -32000, message: 'this tool cannot be called from an app' } });

    // With no answer there is only Angular's own text, which names the API's URL.
    (deps.callTool as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new HttpErrorResponse({ status: 0, url: 'https://api.internal/tools' }),
    );
    await bridge.handle({ jsonrpc: '2.0', id: 'c', method: 'tools/call', params: { name: 'x', arguments: {} } });
    expect(posted[2]).toEqual({ jsonrpc: '2.0', id: 'c', error: { code: -32000, message: 'The tool call failed' } });
  });

  it('opens only web links, and only when the person agrees', async () => {
    const { bridge, deps, posted } = setup();
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/open-link', params: { url: 'javascript:alert(1)' } });
    expect(deps.openLink).not.toHaveBeenCalled();
    expect(posted[0].error?.code).toBe(-32602);
    (deps.openLink as ReturnType<typeof vi.fn>).mockResolvedValueOnce(false);
    await bridge.handle({ jsonrpc: '2.0', id: 2, method: 'ui/open-link', params: { url: 'https://example.com' } });
    expect(posted[1].error?.message).toContain('chose not to open');
  });

  it('puts ui/message text in the composer, resizes, and refuses unknown methods', async () => {
    const { bridge, deps, posted } = setup();
    await bridge.handle({
      jsonrpc: '2.0',
      id: 1,
      method: 'ui/message',
      params: { role: 'user', content: { type: 'text', text: 'Book it' } },
    });
    expect(deps.proposeMessage).toHaveBeenCalledWith('Book it');
    await bridge.handle({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { width: 300, height: 420 } });
    expect(deps.resize).toHaveBeenCalledWith(420);
    await bridge.handle({ jsonrpc: '2.0', id: 9, method: 'resources/read', params: {} });
    expect(posted.at(-1)?.error?.code).toBe(-32601);
    await bridge.handle({ not: 'json-rpc' });
    await bridge.handle({ jsonrpc: '2.0', id: 3, result: {} });
    expect(posted).toHaveLength(2);
  });

  it('only asks a started view to tear down', () => {
    const { bridge, posted } = setup();
    bridge.teardown('closed');
    expect(posted).toHaveLength(0);
  });

  it('recognises web urls', () => {
    expect(isWebUrl('https://a.example')).toBe(true);
    expect(isWebUrl('data:text/html,hi')).toBe(false);
  });

  it('saves ui/update-model-context, skipping an identical repeat', async () => {
    const { bridge, deps, posted } = setup();
    const params = { content: [{ type: 'text', text: 'Viewing Tuesday' }], structuredContent: { day: 'tue' } };
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/update-model-context', params });
    await bridge.handle({ jsonrpc: '2.0', id: 2, method: 'ui/update-model-context', params });
    expect(deps.updateModelContext).toHaveBeenCalledTimes(1);
    expect(deps.updateModelContext).toHaveBeenCalledWith(params);
    expect(posted.map(m => m.result)).toEqual([{}, {}]);
  });

  it('rejects a malformed model context, and reports a failed save', async () => {
    const { bridge, deps, posted } = setup();
    await bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/update-model-context', params: { content: 'text' } });
    await bridge.handle({ jsonrpc: '2.0', id: 2, method: 'ui/update-model-context', params: { structuredContent: [1] } });
    expect(posted.map(m => m.error?.code)).toEqual([-32602, -32602]);
    vi.mocked(deps.updateModelContext!).mockRejectedValueOnce(new Error('offline'));
    await bridge.handle({ jsonrpc: '2.0', id: 3, method: 'ui/update-model-context', params: { content: [] } });
    expect(posted[2].error).toEqual({ code: -32000, message: 'offline' });
    // The failed update was not remembered, so the retry is sent.
    await bridge.handle({ jsonrpc: '2.0', id: 4, method: 'ui/update-model-context', params: { content: [] } });
    expect(deps.updateModelContext).toHaveBeenCalledTimes(2);
  });

  it('saves model context updates in the order the view sent them', async () => {
    const { bridge, deps } = setup();
    const saved: string[] = [];
    let releaseFirst!: () => void;
    vi.mocked(deps.updateModelContext!)
      .mockImplementationOnce(async ctx => {
        await new Promise<void>(r => (releaseFirst = r));
        saved.push(JSON.stringify(ctx));
      })
      .mockImplementationOnce(async ctx => {
        saved.push(JSON.stringify(ctx));
      });
    const first = bridge.handle({ jsonrpc: '2.0', id: 1, method: 'ui/update-model-context', params: { structuredContent: { n: 1 } } });
    const second = bridge.handle({ jsonrpc: '2.0', id: 2, method: 'ui/update-model-context', params: { structuredContent: { n: 2 } } });
    await vi.waitFor(() => expect(deps.updateModelContext).toHaveBeenCalledTimes(1));
    expect(saved).toEqual([]);
    releaseFirst();
    await Promise.all([first, second]);
    expect(saved).toEqual(['{"structuredContent":{"n":1}}', '{"structuredContent":{"n":2}}']);
  });
});
