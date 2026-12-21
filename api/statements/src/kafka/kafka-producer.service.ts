import { Logger, type OnModuleDestroy, type OnModuleInit } from '@nestjs/common';
import { Kafka, Partitioners, type Producer } from 'kafkajs';
import { buildEnvelope } from '../bus/envelope';
import { UPLOADS_TOPIC } from '../bus/topics';
import type { UploadProducer } from '../bus/upload-producer';
import type { KafkaConfig } from '../config/config';
import type { ContractService } from '../contract/contract.service';
import type { StorageService } from '../storage/storage.service';
import type { WakeService } from './wake.service';

const KAFKA_RETRY_MS = 5_000;

/**
 * Publishes validated envelopes (api/common/contract/envelope.schema.json) on
 * the CueLABS shared Kafka bus (BUS_DRIVER=kafka), then settles api/common so
 * it consumes the message while this request still holds CPU.
 */
export class KafkaProducerService implements UploadProducer, OnModuleInit, OnModuleDestroy {
  private readonly logger = new Logger(KafkaProducerService.name);
  private readonly producer: Producer;
  private connected = false;
  private stopped = false;
  private retryTimer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    kafka: KafkaConfig,
    private readonly contract: ContractService,
    private readonly storage: StorageService,
    private readonly wake: WakeService,
  ) {
    const kafkaClient = new Kafka({
      clientId: 'expendit-api-statements',
      brokers: kafka.brokers,
      ...(kafka.username
        ? {
            // SASL/SCRAM over TLS, one user per service (S-11).
            ssl: kafka.sslCa ? { ca: [kafka.sslCa] } : true,
            sasl: { mechanism: 'scram-sha-256' as const, username: kafka.username, password: kafka.password },
          }
        : {}),
    });
    this.producer = kafkaClient.producer({
      idempotent: true,
      maxInFlightRequests: 1,
      allowAutoTopicCreation: false,
      // Keyed partitioning (murmur2). Each topic has one producing service,
      // so the clients' differing hash functions never split a key.
      createPartitioner: Partitioners.DefaultPartitioner,
    });
    this.producer.on('producer.disconnect', () => (this.connected = false));
  }

  async onModuleInit(): Promise<void> {
    // Don't block startup on Kafka: /ready reports it, and the connect retries until it lands. A new instance on
    // Direct VPC egress can have no outbound route for its first 40 to 55 s.
    void this.connectWithRetry();
  }

  async onModuleDestroy(): Promise<void> {
    this.stopped = true;
    clearTimeout(this.retryTimer);
    await this.producer.disconnect();
  }

  get isReady(): boolean {
    return this.connected;
  }

  async send(event: string, key: string, data: object): Promise<void> {
    const envelope = await buildEnvelope(this.contract, this.storage, event, data);
    await this.connect();
    await this.producer.send({ topic: UPLOADS_TOPIC, acks: -1, messages: [{ key, value: JSON.stringify(envelope) }] });
    await this.wake.common('upload.received');
  }

  private async connectWithRetry(): Promise<void> {
    try {
      await this.connect();
    } catch (error) {
      this.logger.warn({ message: 'kafka not reachable yet', error: (error as Error).message });
      if (!this.stopped) this.retryTimer = setTimeout(() => void this.connectWithRetry(), KAFKA_RETRY_MS);
    }
  }

  private async connect(): Promise<void> {
    if (this.connected) return;
    await this.producer.connect();
    this.connected = true;
  }
}
