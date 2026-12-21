import { Controller, Get, HttpStatus, Inject, Res } from '@nestjs/common';
import type { Response } from 'express';
import { UPLOAD_PRODUCER, type UploadProducer } from '../bus/upload-producer';
import { StorageService } from '../storage/storage.service';

@Controller()
export class HealthController {
  constructor(
    @Inject(UPLOAD_PRODUCER) private readonly producer: UploadProducer,
    private readonly storage: StorageService,
  ) {}

  /** Liveness: the process is up. */
  @Get('health')
  health() {
    return { status: 'healthy' };
  }

  /** Readiness: can hand off an upload (bucket reachable, and Kafka connected when BUS_DRIVER=kafka). */
  @Get('ready')
  async ready(@Res() response: Response) {
    try {
      await this.storage.ready();
      if (!this.producer.isReady) throw new Error('bus');
      response.status(HttpStatus.OK).json({ status: 'ready' });
    } catch {
      response.status(HttpStatus.SERVICE_UNAVAILABLE).json({ status: 'not_ready' });
    }
  }
}
