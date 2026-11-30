import { JsonLogger } from './json-logger';

describe('JsonLogger', () => {
  const original = process.env.DD_VERSION;
  let lines: string[];

  beforeEach(() => {
    lines = [];
    jest.spyOn(process.stdout, 'write').mockImplementation((chunk) => {
      lines.push(String(chunk));
      return true;
    });
  });

  afterEach(() => {
    jest.restoreAllMocks();
    if (original === undefined) delete process.env.DD_VERSION;
    else process.env.DD_VERSION = original;
  });

  it('carries the release in dd.version when DD_VERSION is set', () => {
    process.env.DD_VERSION = 'sha-1a2b3c4';
    new JsonLogger().log('line');
    expect(JSON.parse(lines[0] ?? '{}')['dd.version']).toBe('sha-1a2b3c4');
  });

  it('omits dd.version when DD_VERSION is unset', () => {
    delete process.env.DD_VERSION;
    new JsonLogger().log('line');
    expect(JSON.parse(lines[0] ?? '{}')).not.toHaveProperty('dd.version');
  });
});
