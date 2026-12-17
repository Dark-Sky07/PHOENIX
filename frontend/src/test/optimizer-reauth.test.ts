// @vitest-environment jsdom

import axios, { AxiosError, type AxiosAdapter, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { setupAxios } from '@/api/axios-init';
import { HttpUtil } from '@/utils';

describe('VPS Optimizer recent-authentication response handling', () => {
  const originalAdapter = axios.defaults.adapter;
  const originalBaseURL = axios.defaults.baseURL;
  let consoleError: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});
    axios.interceptors.request.clear();
    axios.interceptors.response.clear();
    document.head.insertAdjacentHTML('beforeend', '<meta name="csrf-token" content="optimizer-test-csrf">');
    setupAxios();
  });

  afterEach(() => {
    axios.interceptors.request.clear();
    axios.interceptors.response.clear();
    axios.defaults.adapter = originalAdapter;
    axios.defaults.baseURL = originalBaseURL;
    document.querySelector('meta[name="csrf-token"]')?.remove();
    consoleError.mockRestore();
  });

  it('keeps a still-authenticated optimizer request in place when only recent authentication expired', async () => {
    axios.defaults.adapter = (async (config) => {
      const response: AxiosResponse = {
        data: { success: false, msg: 'recent reauthentication required; confirm your password before this sensitive action' },
        status: 428,
        statusText: 'Precondition Required',
        headers: {},
        config,
      };
      throw new AxiosError('Request failed with status code 428', 'ERR_BAD_REQUEST', config as InternalAxiosRequestConfig, undefined, response);
    }) as AxiosAdapter;

    const result = await HttpUtil.post('/panel/api/server/optimizer/actions', { action: 'set_swappiness', swappiness: 50 }, {
      silent: true,
      headers: { 'Content-Type': 'application/json' },
    });

    expect(result.success).toBe(false);
    expect(result.msg).toContain('recent reauthentication required');
  });
});
