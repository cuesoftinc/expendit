import { Module } from '@nestjs/common';
import { BusModule } from '../bus/bus.module';
import { StorageModule } from '../storage/storage.module';
import { HealthController } from './health.controller';

@Module({
  imports: [BusModule, StorageModule],
  controllers: [HealthController],
})
export class HealthModule {}
