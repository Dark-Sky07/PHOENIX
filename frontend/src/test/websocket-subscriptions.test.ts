import { afterEach, describe, expect, it, vi } from 'vitest';

import { WebSocketClient } from '@/api/websocket';

type Listener = () => void;

class MockWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 3;
  static instances: MockWebSocket[] = [];

  readyState = MockWebSocket.CONNECTING;
  sent: string[] = [];
  private listeners = new Map<string, Listener[]>();

  constructor(_url: string) {
    MockWebSocket.instances.push(this);
  }

  addEventListener(type: string, listener: Listener) {
    const list = this.listeners.get(type) ?? [];
    list.push(listener);
    this.listeners.set(type, list);
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    this.readyState = MockWebSocket.CLOSED;
    this.emit('close');
  }

  open() {
    this.readyState = MockWebSocket.OPEN;
    this.emit('open');
  }

  private emit(type: string) {
    for (const listener of this.listeners.get(type) ?? []) listener();
  }
}

afterEach(() => {
  MockWebSocket.instances = [];
  vi.unstubAllGlobals();
});

describe('WebSocketClient topic subscriptions', () => {
  it('sends the current server-topic union on connect and handler changes', () => {
    vi.stubGlobal('window', {
      location: { protocol: 'https:', host: 'panel.test' },
    });
    vi.stubGlobal('WebSocket', MockWebSocket);

    const client = new WebSocketClient('/panel/');
    const status = () => {};
    const stats = () => {};
    const localLifecycle = () => {};

    client.on('status', status);
    client.on('connected', localLifecycle);
    client.connect();

    const socket = MockWebSocket.instances[0];
    socket.open();
    expect(JSON.parse(socket.sent[0])).toEqual({ type: 'subscriptions', topics: ['status'] });

    client.on('client_stats', stats);
    expect(JSON.parse(socket.sent[1])).toEqual({ type: 'subscriptions', topics: ['status', 'client_stats'] });

    client.off('status', status);
    expect(JSON.parse(socket.sent[2])).toEqual({ type: 'subscriptions', topics: ['client_stats'] });
  });
});
