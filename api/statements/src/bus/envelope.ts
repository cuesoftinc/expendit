import { createHash, randomUUID } from 'node:crypto';
import type { ContractService } from '../contract/contract.service';
import type { StorageService } from '../storage/storage.service';
import { ENVELOPE_VERSION } from './topics';

export interface Envelope {
  type: string;
  version: string;
  id: string;
  request_id: string;
  produced_at: string;
  data_ref: object;
}

/**
 * Validates `data`, writes it to tmp/ and returns the validated envelope that
 * points at it. Every product can read the bus lanes and the payload holds the
 * file name, so the message carries only the pointer (S-3 claim-check,
 * docs/system-design.md §16 I-18). Both bus drivers publish exactly this.
 */
export const buildEnvelope = async (
  contract: ContractService,
  storage: StorageService,
  event: string,
  data: object,
): Promise<Envelope> => {
  contract.validateData(event, data);
  const id = randomUUID();
  const body = Buffer.from(JSON.stringify(data));
  const dataRef = await storage.store(
    `${storage.prefix}/tmp/claims/${id}.json`,
    body,
    'application/json',
    createHash('sha256').update(body).digest('hex'),
  );
  const envelope: Envelope = {
    type: event,
    version: ENVELOPE_VERSION,
    id,
    request_id: randomUUID(),
    produced_at: new Date().toISOString(),
    data_ref: dataRef,
  };
  contract.validateEnvelope(envelope);
  return envelope;
};
