import { join } from 'node:path';
import { Test } from '@nestjs/testing';
import { CONFIG, type Config } from '../config/config';
import { ConfigModule } from '../config/config.module';
import { ContractModule } from '../contract/contract.module';
import { KafkaProducerService } from '../kafka/kafka-producer.service';
import { StorageService } from '../storage/storage.service';
import { BusModule } from './bus.module';
import { PubSubProducerService } from './pubsub-producer.service';
import { UPLOAD_PRODUCER, type UploadProducer } from './upload-producer';

const kafkaClient = jest.fn().mockImplementation(() => ({
  producer: () => ({ connect: jest.fn().mockResolvedValue(undefined), disconnect: jest.fn(), on: jest.fn(), send: jest.fn() }),
}));
jest.mock('kafkajs', () => ({
  Kafka: function Kafka(...args: unknown[]) {
    return kafkaClient(...args);
  },
  Partitioners: { DefaultPartitioner: jest.fn() },
}));

const CONTRACT_DIR = process.env.CONTRACT_DIR ?? join(__dirname, '..', '..', '..', 'common', 'contract');

const build = async (bus: Config['bus']): Promise<{ producer: UploadProducer; close: () => Promise<void> }> => {
  const config = {
    bus,
    storage: { prefix: 'expendit/test' },
    contractDir: CONTRACT_DIR,
  } as unknown as Config;
  const moduleRef = await Test.createTestingModule({
    imports: [ConfigModule, ContractModule, BusModule],
  })
    .overrideProvider(CONFIG)
    .useValue(config)
    .overrideProvider(StorageService)
    .useValue({})
    .compile();
  return { producer: moduleRef.get<UploadProducer>(UPLOAD_PRODUCER), close: () => moduleRef.close() };
};

describe('BusModule', () => {
  beforeEach(() => kafkaClient.mockClear());

  it('builds the Kafka producer for kafka', async () => {
    const { producer, close } = await build({
      driver: 'kafka',
      kafka: { brokers: ['localhost:9092'], username: '', password: '', sslCa: '' },
      wakeCommonUrl: '',
    });
    expect(producer).toBeInstanceOf(KafkaProducerService);
    expect(kafkaClient).toHaveBeenCalledTimes(1);
    await close();
  });

  it('builds the Pub/Sub producer for pubsub and never creates a Kafka client', async () => {
    const { producer, close } = await build({ driver: 'pubsub', project: 'expendit-test', topicPrefix: 'expendit' });
    expect(producer).toBeInstanceOf(PubSubProducerService);
    expect(producer.isReady).toBe(true);
    expect(kafkaClient).not.toHaveBeenCalled();
    await close();
  });
});
