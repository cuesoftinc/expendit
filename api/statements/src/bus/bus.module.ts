import { Module } from '@nestjs/common';
import { CONFIG, type Config } from '../config/config';
import { ContractService } from '../contract/contract.service';
import { KafkaProducerService } from '../kafka/kafka-producer.service';
import { WakeService } from '../kafka/wake.service';
import { StorageModule } from '../storage/storage.module';
import { StorageService } from '../storage/storage.service';
import { PubSubProducerService } from './pubsub-producer.service';
import { UPLOAD_PRODUCER, type UploadProducer } from './upload-producer';

/**
 * Builds the upload producer for BUS_DRIVER. Only the chosen driver is
 * constructed, so a Pub/Sub deployment never creates a Kafka client.
 */
@Module({
  imports: [StorageModule],
  providers: [
    {
      provide: UPLOAD_PRODUCER,
      inject: [CONFIG, ContractService, StorageService],
      useFactory: (config: Config, contract: ContractService, storage: StorageService): UploadProducer =>
        config.bus.driver === 'pubsub'
          ? new PubSubProducerService(config.bus, contract, storage)
          : new KafkaProducerService(config.bus.kafka, contract, storage, new WakeService(config.bus.wakeCommonUrl)),
    },
  ],
  exports: [UPLOAD_PRODUCER],
})
export class BusModule {}
