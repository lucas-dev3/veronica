// Hands the sound of the microphone to the page, in blocks of 0.05 s.
registerProcessor(
  "voice",
  class extends AudioWorkletProcessor {
    block = new Float32Array(800);
    at = 0;
    process([input]) {
      for (const sample of input[0] ?? []) {
        this.block[this.at++] = sample;
        if (this.at === this.block.length) {
          this.port.postMessage(this.block.slice());
          this.at = 0;
        }
      }
      return true;
    }
  },
);
