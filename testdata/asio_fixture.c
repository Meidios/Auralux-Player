// Test-only x64 BASSASIO state machine. No device I/O or audio callbacks.
// 0 and 4 work, 1 fails channel bind, 2 fails start, 3 fails initialization.
#define API __declspec(dllexport) int
static int device = -1, running, input, output, paused, offline;

API FixtureDisconnect(int disconnect) {
    running = 0;
    offline = disconnect;
    return 1;
}
typedef void (*Notify)(unsigned, void *);
static Notify notify, previous;
static void *token, *old_token;
API BASS_ASIO_SetNotify(Notify next, void *user) {
    if (!next) { previous = notify; old_token = token; }
    notify = next;
    token = user;
    return 1;
}
API FixtureNotify(int stale, unsigned kind) {
    Notify fn = stale ? previous : notify;
    if (!fn) return 0;
    fn(kind, stale ? old_token : token);
    return 1;
}
static int reject_input;
API FixtureRejectInput(int reject) {
    reject_input = reject;
    return 1;
}
API BASS_ASIO_GetVersion(void) { return 0x01040300; }
API BASS_ASIO_ErrorGetCode(void) { return -1; }
API BASS_ASIO_SetUnicode(int enabled) { return enabled; }
API BASS_ASIO_SetWindow(void *window) { return 1; }
API BASS_ASIO_GetDeviceInfo(unsigned index, void *info) { return index < 5; }
API BASS_ASIO_Init(unsigned index, unsigned flags) {
    if (device >= 0 || offline || index == 3 || index > 4) return 0;
    device = index;
    return 1;
}
API BASS_ASIO_Free(void) {
    running = input = output = paused = 0;
    device = -1;
    return 1;
}
API BASS_ASIO_IsStarted(void) { return running; }
API BASS_ASIO_Start(unsigned buffer, unsigned threads) {
    if (device < 0 || device == 2 || offline || !(output || input)) return 0;
    return running = 1;
}
API BASS_ASIO_Stop(void) { running = 0; return 1; }
API BASS_ASIO_ChannelEnableBASS(int in, unsigned ch, unsigned handle, int join) {
    if (device < 0 || device == 1 || !handle) return 0;
    if (in && (reject_input || (running && !input))) return 0;
    if (in) input = 1;
    else output = 1;
    return 1;
}
API BASS_ASIO_ChannelReset(int in, unsigned ch, unsigned flags) {
    if (flags & 1) {
        if (in) input = 0;
        else output = 0;
    }
    if (!in && (flags & 4)) paused = 0;
    return 1;
}
API BASS_ASIO_ChannelPause(int in, unsigned ch) {
    if (in || !running || !output || paused) return 0;
    return paused = 1;
}
API BASS_ASIO_ControlPanel(void) { return device >= 0; }
