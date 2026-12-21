import { PubSub } from '@google-cloud/pubsub';
import { Logger, type OnModuleDestroy } from '@nestjs/common';
import type { ContractService } from '../contract/contract.service';
import type { StorageService } from '../storage/storage.service';
import { buildEnvelope } from './envelope';
import { ENVELOPE_VERSION, PRODUCT, pubsubUploadsTopic } from './topics';
import type { UploadProducer } from './upload-producer';

/**
 * The library retries a publish for up to ten minutes. An upload request has
 * 60 s on Cloud Run, so give up sooner and let the caller answer 503.
 */
const PUBLISH_TIMEOUT_MS = 20_000;

/** The one call this producer makes on a Pub/Sub topic. */
export interface PublishTopic {
  publishMessage(message: { data: Buffer; attributes: Record<string, string> }): Promise<string>;
}

/**
 * Publishes validated envelopes (api/common/contract/envelope.schema.json) on
 * the product's own Pub/Sub topic (BUS_DRIVER=pubsub). Push subscriptions
 * deliver them to api/common, so there is nothing to wake and the upload
 * response can say `processing` as soon as Pub/Sub has acknowledged the
 * message. Credentials are the runtime service account (ADC); the emulator is
 * used when PUBSUB_EMULATOR_HOST is set.
 */
export class PubSubProducerService implements UploadProducer, OnModuleDestroy {
  private readonly logger = new Logger(PubSubProducerService.name);
  private readonly client: PubSub | undefined;
  private readonly topic: PublishTopic;
  /** Pub/Sub has no connection to wait for; /ready checks the bucket only. */
  readonly isReady = true;

  constructor(
    pubsub: { project: string; topicPrefix: string },
    private readonly contract: ContractService,
    private readonly storage: StorageService,
    topic?: PublishTopic,
  ) {
    if (topic) {
      this.topic = topic;
    } else {
      this.client = new PubSub({ projectId: pubsub.project });
      // One message per upload: send it at once instead of waiting to fill a batch. No ordering key: common's handlers
      // are idempotent by database state.
      this.topic = this.client.topic(pubsubUploadsTopic(pubsub.topicPrefix), { batching: { maxMessages: 1 } });
    }
  }

  async onModuleDestroy(): Promise<void> {
    await this.client?.close();
  }

  /** `key` is not used: messages are unordered. */
  async send(event: string, _key: string, data: object): Promise<void> {
    const envelope = await buildEnvelope(this.contract, this.storage, event, data);
    const attributes = {
      type: envelope.type,
      request_id: envelope.request_id,
      schema_version: ENVELOPE_VERSION,
      product: PRODUCT,
    };

    const messageId = await withTimeout(
      this.topic.publishMessage({ data: Buffer.from(JSON.stringify(envelope)), attributes }),
      PUBLISH_TIMEOUT_MS,
    );
    this.logger.log({ message: 'published to pubsub', step: 'publish', type: envelope.type, message_id: messageId });
  }
}

const withTimeout = async <T>(work: Promise<T>, ms: number): Promise<T> => {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const deadline = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(`pubsub publish timed out after ${ms} ms`)), ms);
  });
  try {
    return await Promise.race([work, deadline]);
  } finally {
    clearTimeout(timer);
  }
};
