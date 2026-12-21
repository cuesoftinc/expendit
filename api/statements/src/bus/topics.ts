/**
 * The one event this gateway sends (S-13; schema in api/common/contract), and
 * where it travels on each bus driver: the CueLABS shared Kafka lane
 * (docs/system-design.md §16 I-18), or the product's own Pub/Sub topic.
 */
export const UPLOAD_RECEIVED = 'expendit.upload.received';
export const UPLOADS_TOPIC = 'cuelabs.uploads';
/** Pub/Sub topic id for uploads; `prefix` is PUBSUB_TOPIC_PREFIX (api/common/contract/README.md lane mapping). */
export const pubsubUploadsTopic = (prefix: string): string => `${prefix}-uploads`;
/** `<major>.<minor>` of the shared envelope (api/common/contract/envelope.schema.json). */
export const ENVELOPE_VERSION = '1.0';
/** The `product` message attribute on Pub/Sub. */
export const PRODUCT = 'expendit';
