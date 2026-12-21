/**
 * What UploadService needs from the bus: hand over one validated
 * upload.received and say whether the gateway can accept uploads. The module
 * picks the Kafka or the Pub/Sub implementation from BUS_DRIVER.
 */
export interface UploadProducer {
  /** False while the bus is not usable; /ready reports it (Pub/Sub is always usable, so only the bucket gates it). */
  readonly isReady: boolean;
  /**
   * Validates `data`, writes the claim-check, publishes the envelope and
   * resolves once the bus has acknowledged it. `key` is the upload ticket id:
   * Kafka partitions on it, Pub/Sub does not order by it.
   */
  send(event: string, key: string, data: object): Promise<void>;
}

export const UPLOAD_PRODUCER = Symbol('UploadProducer');
