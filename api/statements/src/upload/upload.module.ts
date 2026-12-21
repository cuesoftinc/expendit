import { Module } from '@nestjs/common';
import { BusModule } from '../bus/bus.module';
import { StorageModule } from '../storage/storage.module';
import { TicketService } from '../ticket/ticket.service';
import { TicketUploadInterceptor } from './ticket-upload.interceptor';
import { UploadController } from './upload.controller';
import { UploadService } from './upload.service';

@Module({
  imports: [BusModule, StorageModule],
  controllers: [UploadController],
  providers: [UploadService, TicketService, TicketUploadInterceptor],
})
export class UploadModule {}
