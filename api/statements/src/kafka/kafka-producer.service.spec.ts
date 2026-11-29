import type { Config } from '../config/config';
import type { ContractService } from '../contract/contract.service';
import type { StorageService } from '../storage/storage.service';
import { KafkaProducerService } from './kafka-producer.service';

const connect = jest.fn();
const disconnect = jest.fn().mockResolvedValue(undefined);

jest.mock('kafkajs', () => ({
  Kafka: jest.fn().mockImplementation(() => ({
    producer: () => ({ connect, disconnect, on: jest.fn(), send: jest.fn() }),
  })),
  Partitioners: { DefaultPartitioner: jest.fn() },
}));

const config = { kafka: { brokers: ['localhost:9092'] } } as unknown as Config;

const build = () => new KafkaProducerService(config, {} as ContractService, {} as StorageService);

describe('KafkaProducerService startup connect', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    connect.mockReset();
    disconnect.mockClear();
  });
  afterEach(() => jest.useRealTimers());

  it('retries until Kafka answers, then reports connected', async () => {
    connect
      .mockRejectedValueOnce(new Error('Connection timeout'))
      .mockRejectedValueOnce(new Error('Connection timeout'))
      .mockResolvedValueOnce(undefined);
    const service = build();

    await service.onModuleInit();
    await jest.advanceTimersByTimeAsync(0);
    expect(service.isConnected).toBe(false);

    await jest.advanceTimersByTimeAsync(5_000);
    expect(service.isConnected).toBe(false);

    await jest.advanceTimersByTimeAsync(5_000);
    expect(service.isConnected).toBe(true);
    expect(connect).toHaveBeenCalledTimes(3);
  });

  it('stops retrying once the module is destroyed', async () => {
    connect.mockRejectedValue(new Error('Connection timeout'));
    const service = build();

    await service.onModuleInit();
    await jest.advanceTimersByTimeAsync(0);
    await service.onModuleDestroy();
    await jest.advanceTimersByTimeAsync(60_000);

    expect(connect).toHaveBeenCalledTimes(1);
  });
});
