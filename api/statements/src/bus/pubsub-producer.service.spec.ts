import { join } from 'node:path';
import { PubSub, type Message } from '@google-cloud/pubsub';
import { ContractService } from '../contract/contract.service';
import type { StorageService, StoredObject } from '../storage/storage.service';
import { PubSubProducerService, type PublishTopic } from './pubsub-producer.service';
import { pubsubUploadsTopic, UPLOAD_RECEIVED } from './topics';

const CONTRACT_DIR = process.env.CONTRACT_DIR ?? join(__dirname, '..', '..', '..', 'common', 'contract');
const contract = new ContractService({ contractDir: CONTRACT_DIR });

const stored: Array<{ key: string; data: Buffer }> = [];
const storage = {
  prefix: 'expendit/test',
  store: async (key: string, data: Buffer, contentType: string, sha256: string): Promise<StoredObject> => {
    stored.push({ key, data });
    return { bucket: 'b', key, size: data.length, content_type: contentType, sha256 };
  },
} as unknown as StorageService;

const upload = {
  ticket_id: '9b2f7c1e-1d3a-4b5c-8d6e-7f8091a2b3c4',
  org_id: '0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d',
  target: { kind: 'import_job', id: '7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f' },
  file_name: 'gtbank sept.csv',
  file_type: 'csv',
  object: { bucket: 'b', key: 'expendit/test/tmp/x/y', size: 3, content_type: 'text/csv', sha256: 'a'.repeat(64) },
};

beforeEach(() => (stored.length = 0));

describe('PubSubProducerService publish failures', () => {
  const producerFor = (topic: PublishTopic) =>
    new PubSubProducerService({ project: 'p', topicPrefix: 'expendit' }, contract, storage, topic);

  it('rejects with the publish error, so the caller answers 503', async () => {
    const producer = producerFor({ publishMessage: () => Promise.reject(new Error('unavailable')) });
    await expect(producer.send(UPLOAD_RECEIVED, 'k', upload)).rejects.toThrow('unavailable');
  });

  it('rejects a payload that breaks the contract before writing or publishing anything', async () => {
    const publishMessage = jest.fn();
    await expect(producerFor({ publishMessage }).send(UPLOAD_RECEIVED, 'k', { ticket_id: 'x' })).rejects.toThrow();
    expect(publishMessage).not.toHaveBeenCalled();
    expect(stored).toHaveLength(0);
  });

  it('gives up when the publish never answers', async () => {
    jest.useFakeTimers();
    try {
      const producer = producerFor({ publishMessage: () => new Promise<string>(() => undefined) });
      const result = expect(producer.send(UPLOAD_RECEIVED, 'k', upload)).rejects.toThrow('timed out');
      await jest.advanceTimersByTimeAsync(20_000);
      await result;
    } finally {
      jest.useRealTimers();
    }
  });
});

// Runs against the Pub/Sub emulator (gcloud beta emulators pubsub start). CI sets PUBSUB_EMULATOR_HOST; locally the
// test is skipped without it.
const describeEmulator = process.env.PUBSUB_EMULATOR_HOST ? describe : describe.skip;

describeEmulator('PubSubProducerService against the Pub/Sub emulator', () => {
  const project = 'expendit-test';
  const prefix = `stmt-test-${Date.now()}`;
  const client = new PubSub({ projectId: project });
  const producer = new PubSubProducerService({ project, topicPrefix: prefix }, contract, storage);

  beforeAll(async () => {
    const [topic] = await client.createTopic(pubsubUploadsTopic(prefix));
    await topic.createSubscription(`${prefix}-pull`);
  });

  afterAll(async () => {
    await producer.onModuleDestroy();
    await client.close();
  });

  const pullOne = (): Promise<Message> =>
    new Promise((resolve, reject) => {
      const subscription = client.subscription(`${prefix}-pull`);
      const timer = setTimeout(() => {
        void subscription.close();
        reject(new Error('no message within 15 s'));
      }, 15_000);
      subscription.once('message', (message: Message) => {
        message.ack();
        clearTimeout(timer);
        void subscription.close().then(() => resolve(message));
      });
      subscription.once('error', reject);
    });

  it('publishes a valid envelope with the contract attributes and no ordering key', async () => {
    const pulled = pullOne();
    await producer.send(UPLOAD_RECEIVED, upload.ticket_id, upload);
    const message = await pulled;

    const envelope = JSON.parse(message.data.toString('utf8'));
    expect(() => contract.validateEnvelope(envelope)).not.toThrow();
    expect(envelope).toMatchObject({ type: UPLOAD_RECEIVED, version: '1.0' });
    expect(envelope.request_id).toMatch(/^[0-9a-f-]{36}$/);

    expect(message.attributes).toEqual({
      type: UPLOAD_RECEIVED,
      request_id: envelope.request_id,
      schema_version: '1.0',
      product: 'expendit',
    });
    expect(message.orderingKey).toBeFalsy();

    // Claim-check: the payload sits in tmp/ and the envelope points at it.
    expect(stored).toHaveLength(1);
    expect(envelope.data_ref.key).toBe(stored[0].key);
    expect(JSON.parse(stored[0].data.toString('utf8'))).toEqual(upload);
  });

  it('rejects when the topic does not exist', async () => {
    const missing = new PubSubProducerService({ project, topicPrefix: `${prefix}-missing` }, contract, storage);
    await expect(missing.send(UPLOAD_RECEIVED, 'k', upload)).rejects.toThrow();
    await missing.onModuleDestroy();
  });
});
