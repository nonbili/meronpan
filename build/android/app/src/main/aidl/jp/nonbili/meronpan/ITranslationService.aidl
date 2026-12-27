package jp.nonbili.meronpan;

// Other apps, such as Meron, have a copy of this file. Only add methods at the
// end: the order is the wire format.
interface ITranslationService {
    /** Runs a request from companion/companion.go and returns its JSON reply. Blocks. */
    String call(String method, String payload);
}
