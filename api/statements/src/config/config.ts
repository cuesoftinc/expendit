/**
 * Typed environment config (CueLABS standard: fail fast). Names follow
 * docs/system-design.md §10.3. Nothing else in the service reads
 * process.env.
 */

export interface KafkaConfig {
  brokers: string[];
  username: string;
  password: string;
  sslCa: string;
}

/**
 * Which bus carries upload.received (BUS_DRIVER). Only the chosen driver's
 * settings are read: Pub/Sub needs no KAFKA_* and no WAKE_COMMON_URL.
 */
export type BusConfig =
  | {
      driver: 'kafka';
      kafka: KafkaConfig;
      /**
       * api/common's base URL, woken after each upload.received (scale to zero,
       * docs/system-design.md §16 I-16). Empty where common always runs.
       */
      wakeCommonUrl: string;
    }
  | {
      driver: 'pubsub';
      /** GCP project that holds the topics. */
      project: string;
      /** Topics are `<topicPrefix>-uploads` and so on. */
      topicPrefix: string;
    };

export interface Config {
  port: number;
  corsOrigins: string[];
  bus: BusConfig;
  storage: {
    driver: 'gcs' | 's3';
    bucket: string;
    /** e.g. expendit/stg — every key starts with it. */
    prefix: string;
    endpoint: string;
    accessKey: string;
    secretKey: string;
    useSsl: boolean;
  };
  /** kid -> raw 32-byte Ed25519 public key (S-5; rotation keeps several). */
  ticketPublicKeys: Map<string, Buffer>;
  /** JSON Schemas copied from api/common/contract. */
  contractDir: string;
}

export const CONFIG = Symbol('CONFIG');

const required = (env: NodeJS.ProcessEnv, name: string, missing: string[]): string => {
  const value = env[name]?.trim() ?? '';
  if (!value) missing.push(name);
  return value;
};

const BUS_DRIVERS = ['kafka', 'pubsub'] as const;
const DEFAULT_TOPIC_PREFIX = 'expendit';
/** Pub/Sub topic ids start with a letter and allow letters, digits and - _ . ~ + %. */
const TOPIC_PREFIX = /^[A-Za-z][A-Za-z0-9_.~+%-]*$/;

/** Reads the settings of the chosen bus driver only; unknown drivers and missing settings are reported in `missing`. */
const loadBus = (env: NodeJS.ProcessEnv, missing: string[]): BusConfig => {
  const name = env.BUS_DRIVER?.trim() || 'kafka';
  const driver = BUS_DRIVERS.find((d) => d === name);
  if (!driver) {
    missing.push(`BUS_DRIVER (${BUS_DRIVERS.join('|')}), got "${name}"`);
    return { driver: 'kafka', kafka: { brokers: [], username: '', password: '', sslCa: '' }, wakeCommonUrl: '' };
  }
  if (driver === 'pubsub') {
    const project = env.PUBSUB_PROJECT?.trim() || env.GOOGLE_CLOUD_PROJECT?.trim() || '';
    if (!project) missing.push('PUBSUB_PROJECT (or GOOGLE_CLOUD_PROJECT)');
    const topicPrefix = env.PUBSUB_TOPIC_PREFIX?.trim() || DEFAULT_TOPIC_PREFIX;
    if (!TOPIC_PREFIX.test(topicPrefix)) missing.push(`PUBSUB_TOPIC_PREFIX ("${topicPrefix}" is not a valid topic id prefix)`);
    return { driver, project, topicPrefix };
  }
  const brokers = required(env, 'KAFKA_BROKERS', missing);
  return {
    driver,
    kafka: {
      brokers: brokers.split(',').map((b) => b.trim()).filter(Boolean),
      username: env.KAFKA_USERNAME ?? '',
      password: env.KAFKA_PASSWORD ?? '',
      sslCa: env.KAFKA_SSL_CA ?? '',
    },
    wakeCommonUrl: (env.WAKE_COMMON_URL ?? '').trim(),
  };
};

/** UPLOAD_TICKET_PUBLIC_KEYS="kid1:<base64url raw key>,kid2:<…>". */
export const parsePublicKeys = (raw: string): Map<string, Buffer> => {
  const keys = new Map<string, Buffer>();
  for (const entry of raw.split(',').map((e) => e.trim()).filter(Boolean)) {
    const [kid, encoded] = entry.split(':');
    const key = Buffer.from(encoded ?? '', 'base64url');
    if (!kid || key.length !== 32) {
      throw new Error(`UPLOAD_TICKET_PUBLIC_KEYS: entry "${kid ?? ''}" must be kid:<32-byte base64url Ed25519 key>`);
    }
    keys.set(kid, key);
  }
  return keys;
};

export const loadConfig = (env: NodeJS.ProcessEnv = process.env): Config => {
  const missing: string[] = [];
  const bus = loadBus(env, missing);
  const bucket = required(env, 'STORAGE_BUCKET', missing);
  const prefix = required(env, 'STORAGE_PREFIX', missing);
  const keys = required(env, 'UPLOAD_TICKET_PUBLIC_KEYS', missing);
  const driver = (env.STORAGE_DRIVER ?? 'gcs').trim() as Config['storage']['driver'];
  if (driver !== 'gcs' && driver !== 's3') missing.push('STORAGE_DRIVER (gcs|s3)');
  if (driver === 's3') required(env, 'STORAGE_ENDPOINT', missing);
  if (missing.length) {
    throw new Error(`missing or invalid configuration: ${missing.join(', ')}`);
  }

  return {
    port: Number(env.PORT ?? 8081),
    corsOrigins: (env.CORS_ORIGINS ?? 'http://localhost:3000')
      .split(',')
      .map((o) => o.trim())
      .filter(Boolean),
    bus,
    storage: {
      driver,
      bucket,
      prefix: prefix.replace(/\/+$/, ''),
      endpoint: env.STORAGE_ENDPOINT ?? '',
      accessKey: env.STORAGE_ACCESS_KEY ?? '',
      secretKey: env.STORAGE_SECRET_KEY ?? '',
      useSsl: (env.STORAGE_USE_SSL ?? 'true') !== 'false',
    },
    ticketPublicKeys: parsePublicKeys(keys),
    contractDir: env.CONTRACT_DIR ?? 'contract',
  };
};
