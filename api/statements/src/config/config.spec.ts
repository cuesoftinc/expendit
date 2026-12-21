import { loadConfig } from './config';

const base = {
  STORAGE_BUCKET: 'bucket',
  STORAGE_PREFIX: 'expendit/test/',
  UPLOAD_TICKET_PUBLIC_KEYS: `k1:${Buffer.alloc(32, 1).toString('base64url')}`,
};

describe('loadConfig bus driver', () => {
  it('defaults to kafka and requires KAFKA_BROKERS', () => {
    expect(() => loadConfig({ ...base })).toThrow('KAFKA_BROKERS');
    const { bus } = loadConfig({ ...base, KAFKA_BROKERS: 'a:9092, b:9092', WAKE_COMMON_URL: ' https://common ' });
    expect(bus).toEqual({
      driver: 'kafka',
      kafka: { brokers: ['a:9092', 'b:9092'], username: '', password: '', sslCa: '' },
      wakeCommonUrl: 'https://common',
    });
  });

  it('treats a blank BUS_DRIVER as kafka', () => {
    expect(loadConfig({ ...base, BUS_DRIVER: ' ', KAFKA_BROKERS: 'a:9092' }).bus.driver).toBe('kafka');
  });

  it('starts on pubsub without any KAFKA_* or WAKE_COMMON_URL, and does not read them', () => {
    const { bus } = loadConfig({
      ...base,
      BUS_DRIVER: 'pubsub',
      PUBSUB_PROJECT: 'proj',
      KAFKA_BROKERS: 'ignored:9092',
      WAKE_COMMON_URL: 'https://ignored',
    });
    expect(bus).toEqual({ driver: 'pubsub', project: 'proj', topicPrefix: 'expendit' });
  });

  it('falls back to GOOGLE_CLOUD_PROJECT, and PUBSUB_PROJECT wins when both are set', () => {
    const env = { ...base, BUS_DRIVER: 'pubsub', GOOGLE_CLOUD_PROJECT: 'adc-proj' };
    expect(loadConfig(env).bus).toMatchObject({ project: 'adc-proj' });
    expect(loadConfig({ ...env, PUBSUB_PROJECT: 'explicit' }).bus).toMatchObject({ project: 'explicit' });
  });

  it('requires a project on pubsub', () => {
    expect(() => loadConfig({ ...base, BUS_DRIVER: 'pubsub' })).toThrow('PUBSUB_PROJECT');
  });

  it('reads PUBSUB_TOPIC_PREFIX and rejects an invalid one', () => {
    const env = { ...base, BUS_DRIVER: 'pubsub', PUBSUB_PROJECT: 'proj' };
    expect(loadConfig({ ...env, PUBSUB_TOPIC_PREFIX: 'expendit-stg' }).bus).toMatchObject({ topicPrefix: 'expendit-stg' });
    expect(() => loadConfig({ ...env, PUBSUB_TOPIC_PREFIX: 'goog-nope space' })).toThrow('PUBSUB_TOPIC_PREFIX');
  });

  it('fails at startup on an unknown driver', () => {
    expect(() => loadConfig({ ...base, BUS_DRIVER: 'rabbit', KAFKA_BROKERS: 'a:9092' })).toThrow(
      /BUS_DRIVER \(kafka\|pubsub\), got "rabbit"/,
    );
  });
});
