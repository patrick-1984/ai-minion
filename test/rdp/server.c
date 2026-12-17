#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#include <freerdp/channels/channels.h>
#include <freerdp/channels/cliprdr.h>
#include <freerdp/channels/drdynvc.h>
#include <freerdp/channels/wtsvc.h>
#include <freerdp/crypto/certificate.h>
#include <freerdp/crypto/privatekey.h>
#include <freerdp/freerdp.h>
#include <freerdp/peer.h>
#include <freerdp/server/cliprdr.h>
#include <freerdp/server/rdpgfx.h>
#include <freerdp/session.h>
#include <winpr/ntlm.h>
#include <winpr/ssl.h>
#include <winpr/string.h>
#include <winpr/synch.h>
#include <winpr/wlog.h>

enum { WIDTH = 320, HEIGHT = 240, TILE = 16, PATCH_Y = 32 };
static const char username[] = "fixture";
static const char initial_clipboard[] = "fixture seeded café Ω 💡";
static const char expected_clipboard[] = "minion wrote café Ω 💡";
static const char echoed_clipboard[] = "fixture echoed café Ω 💡";
static const char destination_clipboard[] = "fixture destination café Ω 💡";
static const char transferred_clipboard[] = "fixture transferred café Ω 💡";
static const char changed_clipboard[] = "fixture changed café Ω 💡";

typedef enum
{
	CLIP_INITIAL,
	CLIP_NON_TEXT,
	CLIP_EMPTY,
	CLIP_CHANGED
} ClipOffer;

typedef struct
{
	const char* certificate;
	const char* private_key;
	const char* sam_path;
	const char* password;
	BOOL tls_only;
	BOOL use_gfx;
	BOOL use_clipboard;
	BOOL clipboard_destination;
	ClipOffer clipboard_intermediate;
} Fixture;

typedef struct
{
	rdpContext base;
	HANDLE channels;
	CliprdrServerContext* clipboard;
	const char* clipboard_initial;
	const char* clipboard_expected;
	const char* clipboard_reply;
	ClipOffer clipboard_offer;
	ClipOffer clipboard_intermediate;
	RdpgfxServerContext* gfx;
	UINT32 frame_id;
	BOOL gfx_ready;
	BOOL gfx_frame_open;
	BOOL gfx_ack_seen;
	BOOL active;
	BOOL initial_frame;
	BOOL initial_clipboard_announced;
	BOOL reading_clipboard;
	BOOL clipboard_received;
	BOOL click_seen;
	BOOL key_seen;
	BOOL unicode_seen;
	BOOL high_surrogate_seen;
	BOOL supplementary_seen;
} TestPeer;

static UINT announce_clipboard(CliprdrServerContext* clipboard);

static BOOL transition_clipboard(TestPeer* test, ClipOffer offer)
{
	if (!test->clipboard || test->clipboard_intermediate == CLIP_INITIAL)
		return TRUE;
	test->clipboard_offer = offer;
	switch (offer)
	{
		case CLIP_NON_TEXT:
			puts("clipboard-nontext");
			break;
		case CLIP_EMPTY:
			puts("clipboard-empty");
			break;
		case CLIP_CHANGED:
			puts("clipboard-changed");
			break;
		default:
			break;
	}
	return announce_clipboard(test->clipboard) == CHANNEL_RC_OK;
}

static BOOL begin_gfx_frame(TestPeer* test)
{
	if (!test->gfx)
		return TRUE;
	RDPGFX_START_FRAME_PDU frame = { .timestamp = 0, .frameId = ++test->frame_id };
	test->gfx_frame_open = test->gfx->StartFrame(test->gfx, &frame) == CHANNEL_RC_OK;
	return test->gfx_frame_open;
}

static BOOL end_gfx_frame(TestPeer* test)
{
	if (!test->gfx)
		return TRUE;
	RDPGFX_END_FRAME_PDU frame = { .frameId = test->frame_id };
	test->gfx_frame_open = FALSE;
	return test->gfx->EndFrame(test->gfx, &frame) == CHANNEL_RC_OK;
}

static BOOL paint_gfx_tile(TestPeer* test, UINT32 x, UINT32 y, UINT32 color)
{
	BOOL own_frame = !test->gfx_frame_open;
	if (own_frame && !begin_gfx_frame(test))
		return FALSE;

	RECTANGLE_16 rectangle = {
		.left = (UINT16)x, .top = (UINT16)y, .right = (UINT16)(x + TILE), .bottom = (UINT16)(y + TILE)
	};
	RDPGFX_SOLID_FILL_PDU fill = {
		.surfaceId = 1, .fillRectCount = 1, .fillRects = &rectangle,
		.fillPixel = { .R = (BYTE)(color >> 16), .G = (BYTE)(color >> 8), .B = (BYTE)color, .XA = 0xff }
	};
	return test->gfx->SolidFill(test->gfx, &fill) == CHANNEL_RC_OK &&
	       (!own_frame || end_gfx_frame(test));
}

static BOOL paint_tile(rdpContext* context, UINT32 x, UINT32 y, UINT32 color)
{
	TestPeer* test = (TestPeer*)context;
	if (test->gfx)
		return test->gfx_ready ? paint_gfx_tile(test, x, y, color) : TRUE;

	BYTE pixels[TILE * TILE * 4];
	for (size_t i = 0; i < sizeof(pixels); i += 4)
	{
		pixels[i] = (BYTE)color;
		pixels[i + 1] = (BYTE)(color >> 8);
		pixels[i + 2] = (BYTE)(color >> 16);
		pixels[i + 3] = 0xff;
	}
	BITMAP_DATA rectangle = {
		.destLeft = x, .destTop = y, .destRight = x + TILE - 1, .destBottom = y + TILE - 1,
		.width = TILE, .height = TILE, .bitsPerPixel = 32, .bitmapLength = sizeof(pixels),
		.bitmapDataStream = pixels
	};
	BITMAP_UPDATE update = { .number = 1, .rectangles = &rectangle, .skipCompression = TRUE };
	return context->update->BitmapUpdate(context, &update);
}

static BOOL paint_initial_frame(TestPeer* test)
{
	if (!begin_gfx_frame(test))
		return FALSE;
	for (UINT32 y = 0; y < HEIGHT; y += TILE)
	{
		for (UINT32 x = 0; x < WIDTH; x += TILE)
		{
			UINT32 color = ((x / TILE + y / TILE) % 2 == 0) ? 0x254063 : 0x3f6286;
			if (!paint_tile(&test->base, x, y, color))
				return FALSE;
		}
	}
	return (!test->click_seen || paint_tile(&test->base, 32, PATCH_Y, 0xeba134)) &&
	       (!test->key_seen || paint_tile(&test->base, 64, PATCH_Y, 0x15c973)) &&
	       (!test->unicode_seen || paint_tile(&test->base, 96, PATCH_Y, 0xca56dd)) &&
	       (!test->clipboard_received || paint_tile(&test->base, 128, PATCH_Y, 0x4abde6)) &&
	       (!test->supplementary_seen || paint_tile(&test->base, 160, PATCH_Y, 0xee6363)) &&
	       end_gfx_frame(test);
}

static BOOL on_mouse(rdpInput* input, UINT16 flags, UINT16 x, UINT16 y)
{
	TestPeer* test = (TestPeer*)input->context;
	if (test->active && (flags & PTR_FLAGS_WHEEL) && (flags & WheelRotationMask) == 120)
	{
		puts("wheel-positive");
		return paint_tile(&test->base, 176, PATCH_Y, 0x7d5bbe);
	}
	if (test->active && (flags & PTR_FLAGS_WHEEL) && (flags & WheelRotationMask) == (UINT16)(-120 & WheelRotationMask))
	{
		puts("wheel-negative");
		return paint_tile(&test->base, 192, PATCH_Y, 0x59bc8d);
	}
	if (test->active && flags == PTR_FLAGS_BUTTON1 && x >= 208 && x < 224 && y >= 32 && y < 48)
	{
		puts("mouse-up");
		return paint_tile(&test->base, 208, PATCH_Y, 0xea91c8);
	}
	const UINT16 click = PTR_FLAGS_BUTTON1 | PTR_FLAGS_DOWN;
	if (!test->active || test->click_seen || (flags & click) != click ||
	    x < 32 || x >= 48 || y < 32 || y >= 48)
		return TRUE;
	test->click_seen = TRUE;
	puts("mouse");
	return paint_tile(&test->base, 32, PATCH_Y, 0xeba134);
}

static BOOL on_key(rdpInput* input, UINT16 flags, UINT8 code)
{
	TestPeer* test = (TestPeer*)input->context;
	if (!test->active || test->key_seen || (flags & KBD_FLAGS_RELEASE) || code != 0x1e)
		return TRUE;
	test->key_seen = TRUE;
	puts("key");
	return paint_tile(&test->base, 64, PATCH_Y, 0x15c973) &&
	       transition_clipboard(test, test->clipboard_intermediate);
}

static BOOL on_unicode(rdpInput* input, UINT16 flags, UINT16 code)
{
	TestPeer* test = (TestPeer*)input->context;
	if (!test->active || (flags & KBD_FLAGS_RELEASE))
		return TRUE;
	if (code == 0x03a9 && !test->unicode_seen)
	{
		test->unicode_seen = TRUE;
		puts("unicode");
		return paint_tile(&test->base, 96, PATCH_Y, 0xca56dd) &&
		       transition_clipboard(test, CLIP_CHANGED);
	}
	BOOL surrogate_pair = test->high_surrogate_seen && code == 0xdca1;
	test->high_surrogate_seen = code == 0xd83d;
	if (surrogate_pair && !test->supplementary_seen)
	{
		test->supplementary_seen = TRUE;
		puts("supplementary");
		return paint_tile(&test->base, 160, PATCH_Y, 0xee6363);
	}
	return TRUE;
}

static UINT announce_clipboard(CliprdrServerContext* clipboard)
{
	const TestPeer* test = clipboard->custom;
	CLIPRDR_FORMAT format = { .formatId = test->clipboard_offer == CLIP_NON_TEXT ? CF_DIB : CF_UNICODETEXT };
	CLIPRDR_FORMAT_LIST list = {
		.common = { .msgType = CB_FORMAT_LIST }, .numFormats = 1, .formats = &format
	};
	return clipboard->ServerFormatList(clipboard, &list);
}

static UINT on_client_formats(CliprdrServerContext* clipboard, const CLIPRDR_FORMAT_LIST* list)
{
	TestPeer* test = clipboard->custom;
	CLIPRDR_FORMAT_LIST_RESPONSE ack = {
		.common = { .msgType = CB_FORMAT_LIST_RESPONSE, .msgFlags = CB_RESPONSE_OK }
	};
	UINT result = clipboard->ServerFormatListResponse(clipboard, &ack);
	if (result != CHANNEL_RC_OK)
		return result;
	if (!test->initial_clipboard_announced)
	{
		test->initial_clipboard_announced = TRUE;
		return announce_clipboard(clipboard);
	}
	if (test->reading_clipboard || test->clipboard_received)
		return CHANNEL_RC_OK;
	for (UINT32 i = 0; i < list->numFormats; i++)
	{
		if (list->formats[i].formatId != CF_UNICODETEXT)
			continue;
		CLIPRDR_FORMAT_DATA_REQUEST request = {
			.common = { .msgType = CB_FORMAT_DATA_REQUEST }, .requestedFormatId = CF_UNICODETEXT
		};
		test->reading_clipboard = TRUE;
		return clipboard->ServerFormatDataRequest(clipboard, &request);
	}
	return CHANNEL_RC_OK;
}

static UINT on_client_clipboard_request(CliprdrServerContext* clipboard,
                                        const CLIPRDR_FORMAT_DATA_REQUEST* request)
{
	TestPeer* test = clipboard->custom;
	CLIPRDR_FORMAT_DATA_RESPONSE response = {
		.common = { .msgType = CB_FORMAT_DATA_RESPONSE, .msgFlags = CB_RESPONSE_FAIL }
	};
	WCHAR data[64] = { 0 };
	if (request->requestedFormatId == CF_UNICODETEXT && test->clipboard_offer != CLIP_NON_TEXT)
	{
		const char* text = test->clipboard_initial;
		if (test->clipboard_received)
			text = test->clipboard_reply;
		else if (test->clipboard_offer == CLIP_CHANGED)
			text = changed_clipboard;
		else if (test->clipboard_offer == CLIP_EMPTY)
			text = "";
		SSIZE_T count = ConvertUtf8ToWChar(text, data, ARRAYSIZE(data));
		if (count < 0)
			return ERROR_INVALID_DATA;

		/* The conversion count excludes the terminating NUL. */
		response.common.msgFlags = CB_RESPONSE_OK;
		response.common.dataLen = ((UINT32)count + 1) * sizeof(WCHAR);
		response.requestedFormatData = (const BYTE*)data;
	}
	return clipboard->ServerFormatDataResponse(clipboard, &response);
}

static UINT on_client_clipboard_data(CliprdrServerContext* clipboard,
                                     const CLIPRDR_FORMAT_DATA_RESPONSE* response)
{
	TestPeer* test = clipboard->custom;
	if (!test->reading_clipboard)
		return CHANNEL_RC_OK;
	test->reading_clipboard = FALSE;

	WCHAR expected[64];
	SSIZE_T count = ConvertUtf8ToWChar(test->clipboard_expected, expected, ARRAYSIZE(expected));
	if (count <= 0 || response->common.msgFlags != CB_RESPONSE_OK ||
	    response->common.dataLen != ((UINT32)count + 1) * sizeof(WCHAR) ||
	    memcmp(response->requestedFormatData, expected, response->common.dataLen) != 0)
		return CHANNEL_RC_OK;

	test->clipboard_received = TRUE;
	test->clipboard_offer = CLIP_INITIAL;
	puts("clipboard");
	if (!paint_tile(&test->base, 128, PATCH_Y, 0x4abde6))
		return ERROR_INTERNAL_ERROR;
	return announce_clipboard(clipboard);
}

static BOOL open_clipboard(TestPeer* test)
{
	if (!WTSVirtualChannelManagerIsChannelJoined(test->channels, CLIPRDR_SVC_CHANNEL_NAME))
		return TRUE;

	CliprdrServerContext* clipboard = cliprdr_server_context_new(test->channels);
	if (!clipboard)
		return FALSE;
	test->clipboard = clipboard;
	clipboard->custom = test;
	clipboard->rdpcontext = &test->base;
	clipboard->useLongFormatNames = TRUE;
	clipboard->ClientFormatList = on_client_formats;
	clipboard->ClientFormatDataRequest = on_client_clipboard_request;
	clipboard->ClientFormatDataResponse = on_client_clipboard_data;
	if (clipboard->Open(clipboard) != CHANNEL_RC_OK)
		return FALSE;

	CLIPRDR_GENERAL_CAPABILITY_SET general = {
		.capabilitySetType = CB_CAPSTYPE_GENERAL, .capabilitySetLength = CB_CAPSTYPE_GENERAL_LEN,
		.version = CB_CAPS_VERSION_2, .generalFlags = CB_USE_LONG_FORMAT_NAMES
	};
	CLIPRDR_CAPABILITIES capabilities = {
		.common = { .msgType = CB_CLIP_CAPS, .dataLen = 4 + CB_CAPSTYPE_GENERAL_LEN },
		.cCapabilitiesSets = 1, .capabilitySets = (CLIPRDR_CAPABILITY_SET*)&general
	};
	CLIPRDR_MONITOR_READY ready = { .common = { .msgType = CB_MONITOR_READY } };
	return clipboard->ServerCapabilities(clipboard, &capabilities) == CHANNEL_RC_OK &&
	       clipboard->MonitorReady(clipboard, &ready) == CHANNEL_RC_OK;
}

static UINT gfx_capabilities(RdpgfxServerContext* gfx, const RDPGFX_CAPS_ADVERTISE_PDU* advertised)
{
	TestPeer* test = gfx->custom;
	RDPGFX_CAPSET* selected = NULL;
	for (UINT16 i = 0; i < advertised->capsSetCount; i++)
	{
		if (advertised->capsSets[i].version == RDPGFX_CAPVERSION_8)
		{
			selected = &advertised->capsSets[i];
			break;
		}
	}
	if (!selected)
		return ERROR_NOT_SUPPORTED;

	RDPGFX_CAPS_CONFIRM_PDU confirm = { .capsSet = selected };
	MONITOR_DEF monitor = { .right = WIDTH - 1, .bottom = HEIGHT - 1, .flags = MONITOR_PRIMARY };
	RDPGFX_RESET_GRAPHICS_PDU reset = {
		.width = WIDTH, .height = HEIGHT, .monitorCount = 1, .monitorDefArray = &monitor
	};
	RDPGFX_CREATE_SURFACE_PDU create = {
		.surfaceId = 1, .width = WIDTH, .height = HEIGHT, .pixelFormat = GFX_PIXEL_FORMAT_XRGB_8888
	};
	RDPGFX_MAP_SURFACE_TO_OUTPUT_PDU map = { .surfaceId = 1 };
	if (gfx->CapsConfirm(gfx, &confirm) != CHANNEL_RC_OK ||
	    gfx->ResetGraphics(gfx, &reset) != CHANNEL_RC_OK ||
	    gfx->CreateSurface(gfx, &create) != CHANNEL_RC_OK ||
	    gfx->MapSurfaceToOutput(gfx, &map) != CHANNEL_RC_OK)
		return ERROR_INTERNAL_ERROR;
	test->gfx_ready = TRUE;
	puts("gfx");
	return CHANNEL_RC_OK;
}

static UINT gfx_ack(RdpgfxServerContext* gfx, const RDPGFX_FRAME_ACKNOWLEDGE_PDU* ack)
{
	TestPeer* test = gfx->custom;
	if (!test->gfx_ack_seen && ack->frameId > 0 && ack->frameId <= test->frame_id)
	{
		test->gfx_ack_seen = TRUE;
		puts("gfx-ack");
	}
	return CHANNEL_RC_OK;
}

static BOOL initialize_gfx(TestPeer* test)
{
	test->gfx = rdpgfx_server_context_new(test->channels);
	if (!test->gfx)
		return FALSE;
	test->gfx->custom = test;
	test->gfx->rdpcontext = &test->base;
	test->gfx->CapsAdvertise = gfx_capabilities;
	test->gfx->FrameAcknowledge = gfx_ack;
	return test->gfx->Initialize(test->gfx, TRUE);
}

static BOOL set_desktop_size(freerdp_peer* peer)
{
	rdpSettings* settings = peer->context->settings;
	return freerdp_settings_set_uint32(settings, FreeRDP_DesktopWidth, WIDTH) &&
	       freerdp_settings_set_uint32(settings, FreeRDP_DesktopHeight, HEIGHT);
}

static BOOL server_logon(freerdp_peer* peer, const SEC_WINNT_AUTH_IDENTITY* identity, BOOL automatic)
{
	(void)identity;
	const Fixture* fixture = peer->ContextExtra;
	return fixture->tls_only ? !automatic : automatic;
}

static BOOL post_connect(freerdp_peer* peer)
{
	const Fixture* fixture = peer->ContextExtra;
	if (fixture->tls_only)
	{
		rdpSettings* settings = peer->context->settings;
		const char* user = freerdp_settings_get_string(settings, FreeRDP_Username);
		const char* pass = freerdp_settings_get_string(settings, FreeRDP_Password);
		const char* domain = freerdp_settings_get_string(settings, FreeRDP_Domain);
		if (!user || strcmp(user, username) != 0 || !pass || strcmp(pass, fixture->password) != 0 ||
		    (domain && *domain))
			return FALSE;
	}
	return !fixture->use_clipboard || open_clipboard((TestPeer*)peer->context);
}

static BOOL activated(freerdp_peer* peer)
{
	TestPeer* test = (TestPeer*)peer->context;
	test->active = TRUE;
	test->initial_frame = TRUE;
	if (!peer->context->update->SaveSessionInfo(peer->context, INFO_TYPE_LOGON_PLAIN_NOTIFY, NULL))
		return FALSE;
	puts("authenticated");
	return TRUE;
}

static void release_context(freerdp_peer* peer, rdpContext* context)
{
	(void)peer;
	TestPeer* test = (TestPeer*)context;
	if (!test)
		return;
	if (test->clipboard)
	{
		test->clipboard->Close(test->clipboard);
		cliprdr_server_context_free(test->clipboard);
	}
	if (test->gfx)
		rdpgfx_server_context_free(test->gfx);
	if (test->channels)
		WTSCloseServer(test->channels);
}

static BOOL configure(freerdp_peer* peer, const Fixture* fixture)
{
	rdpSettings* settings = peer->context->settings;
	rdpPrivateKey* key = freerdp_key_new_from_file_enc(fixture->private_key, NULL);
	if (!key)
		return FALSE;
	if (!freerdp_settings_set_pointer_len(settings, FreeRDP_RdpServerRsaKey, key, 1))
	{
		freerdp_key_free(key);
		return FALSE;
	}

	rdpCertificate* certificate = freerdp_certificate_new_from_file(fixture->certificate);
	if (!certificate)
		return FALSE;
	if (!freerdp_settings_set_pointer_len(settings, FreeRDP_RdpServerCertificate, certificate, 1))
	{
		freerdp_certificate_free(certificate);
		return FALSE;
	}
	return freerdp_settings_set_bool(settings, FreeRDP_RdpSecurity, FALSE) &&
	       freerdp_settings_set_bool(settings, FreeRDP_TlsSecurity, fixture->tls_only) &&
	       freerdp_settings_set_bool(settings, FreeRDP_NlaSecurity, !fixture->tls_only) &&
	       freerdp_settings_set_bool(settings, FreeRDP_ExtSecurity, FALSE) &&
	       freerdp_settings_set_bool(settings, FreeRDP_RdstlsSecurity, FALSE) &&
	       freerdp_settings_set_bool(settings, FreeRDP_UnicodeInput, TRUE) &&
	       freerdp_settings_set_bool(settings, FreeRDP_SupportGraphicsPipeline, fixture->use_gfx) &&
	       freerdp_settings_set_uint32(settings, FreeRDP_ColorDepth, 32) &&
	       freerdp_settings_set_string(settings, FreeRDP_NtlmSamFile, fixture->sam_path);
}

static void serve_peer(int connection, Fixture* fixture)
{
	freerdp_peer* peer = freerdp_peer_new(connection);
	if (!peer)
	{
		close(connection);
		return;
	}
	peer->ContextExtra = fixture;
	peer->ContextSize = sizeof(TestPeer);
	peer->ContextFree = release_context;
	if (!freerdp_peer_context_new(peer))
		goto done;

	TestPeer* test = (TestPeer*)peer->context;
	test->clipboard_initial = fixture->clipboard_destination ? destination_clipboard : initial_clipboard;
	test->clipboard_expected = fixture->clipboard_destination ? echoed_clipboard : expected_clipboard;
	test->clipboard_reply = fixture->clipboard_destination ? transferred_clipboard : echoed_clipboard;
	test->clipboard_intermediate = fixture->clipboard_intermediate;
	test->channels = WTSOpenServerA((LPSTR)peer->context);
	if (!test->channels || !configure(peer, fixture) ||
	    (fixture->use_gfx && !initialize_gfx(test)))
		goto done;
	peer->Capabilities = set_desktop_size;
	peer->Logon = server_logon;
	peer->PostConnect = post_connect;
	peer->Activate = activated;
	peer->context->input->MouseEvent = on_mouse;
	peer->context->input->KeyboardEvent = on_key;
	peer->context->input->UnicodeKeyboardEvent = on_unicode;

	if (!peer->Initialize(peer))
		goto done;

	while (TRUE)
	{
		HANDLE events[8] = { 0 };
		HANDLE gfx_event = test->gfx ? rdpgfx_server_get_event_handle(test->gfx) : NULL;
		DWORD count = peer->GetEventHandles(peer, events, ARRAYSIZE(events) - 3);
		if (!count)
			break;
		events[count++] = WTSVirtualChannelManagerGetEventHandle(test->channels);
		if (test->clipboard)
			events[count++] = test->clipboard->GetEventHandle(test->clipboard);
		if (gfx_event)
			events[count++] = gfx_event;
		if (WaitForMultipleObjects(count, events, FALSE, INFINITE) == WAIT_FAILED ||
		    !peer->CheckFileDescriptor(peer) ||
		    !WTSVirtualChannelManagerCheckFileDescriptorEx(test->channels, test->active))
			break;
		if (test->clipboard &&
		    WaitForSingleObject(test->clipboard->GetEventHandle(test->clipboard), 0) == WAIT_OBJECT_0 &&
		    test->clipboard->CheckEventHandle(test->clipboard) != CHANNEL_RC_OK)
			break;
		if (test->gfx && test->active && !gfx_event &&
		    WTSVirtualChannelManagerGetDrdynvcState(test->channels) == DRDYNVC_STATE_READY &&
		    !test->gfx->Open(test->gfx))
			break;
		if (gfx_event && WaitForSingleObject(gfx_event, 0) == WAIT_OBJECT_0 &&
		    rdpgfx_server_handle_messages(test->gfx) != CHANNEL_RC_OK)
			break;
		if (test->initial_frame && (!test->gfx || test->gfx_ready))
		{
			test->initial_frame = FALSE;
			if (!paint_initial_frame(test))
				break;
			puts("frame");
		}
	}

	peer->Disconnect(peer);
done:
	freerdp_peer_context_free(peer);
	freerdp_peer_free(peer);
	puts("closed");
}

static BOOL write_sam(const char* path, const char* password)
{
	BYTE hash[16];
	if (!NTOWFv1A(password, (UINT32)strlen(password), hash))
		return FALSE;
	int fd = open(path, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
	if (fd < 0)
		return FALSE;
	FILE* sam = fdopen(fd, "w");
	if (!sam)
	{
		close(fd);
		unlink(path);
		return FALSE;
	}

	fprintf(sam, "%s:::", username);
	for (size_t i = 0; i < sizeof(hash); i++)
		fprintf(sam, "%02x", hash[i]);
	fputs(":\n", sam);
	explicit_bzero(hash, sizeof(hash));
	BOOL success = fclose(sam) == 0;
	if (!success)
		unlink(path);
	return success;
}

static BOOL enabled(const char* name)
{
	const char* value = getenv(name);
	return value && strcmp(value, "1") == 0;
}

static ClipOffer clipboard_intermediate(void)
{
	const char* mode = getenv("MINION_RDP_FIXTURE_CLIP_STATES");
	if (mode && strcmp(mode, "nontext") == 0)
		return CLIP_NON_TEXT;
	if (mode && strcmp(mode, "empty") == 0)
		return CLIP_EMPTY;
	return CLIP_INITIAL;
}

int main(int argc, char** argv)
{
	const char* password = getenv("MINION_FIXTURE_PASSWORD");
	if (!password || strlen(password) < 16 || strlen(password) > 128 ||
	    !WLog_SetLogLevel(WLog_GetRoot(), WLOG_OFF) ||
	    !winpr_InitializeSSL(WINPR_SSL_INIT_DEFAULT))
	{
		fputs("fixture_setup_failed\n", stderr);
		return EXIT_FAILURE;
	}
	if (argc == 3 && strcmp(argv[1], "sam") == 0)
		return write_sam(argv[2], password) ? EXIT_SUCCESS : EXIT_FAILURE;

	if (argc != 6 || (strcmp(argv[1], "nla") != 0 && strcmp(argv[1], "tls") != 0))
	{
		fputs("usage: rdp-fixture nla|tls PORT CERT KEY SAM\n", stderr);
		return EXIT_FAILURE;
	}
	char* end = NULL;
	long port = strtol(argv[2], &end, 10);
	if (!*argv[2] || *end || port < 0 || port > 65535 ||
	    access(argv[3], R_OK) || access(argv[4], R_OK) || access(argv[5], R_OK) ||
	    !WTSRegisterWtsApiFunctionTable(FreeRDP_InitWtsApi()))
		return EXIT_FAILURE;

	Fixture fixture = {
		.certificate = argv[3], .private_key = argv[4], .sam_path = argv[5],
		.password = password, .tls_only = strcmp(argv[1], "tls") == 0,
		.use_gfx = enabled("MINION_FIXTURE_GFX"),
		.use_clipboard = !enabled("MINION_FIXTURE_NO_CLIPBOARD"),
		.clipboard_destination = enabled("MINION_FIXTURE_DESTINATION"),
		.clipboard_intermediate = clipboard_intermediate()
	};
	signal(SIGPIPE, SIG_IGN);
	setvbuf(stdout, NULL, _IOLBF, 0);

	int listener = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, IPPROTO_TCP);
	if (listener < 0)
		return EXIT_FAILURE;
	int reuse = 1;
	struct sockaddr_in address = {
		.sin_family = AF_INET, .sin_port = htons((UINT16)port),
		.sin_addr = { .s_addr = htonl(INADDR_LOOPBACK) }
	};
	socklen_t length = sizeof(address);
	if (setsockopt(listener, SOL_SOCKET, SO_REUSEADDR, &reuse, sizeof(reuse)) ||
	    bind(listener, (struct sockaddr*)&address, length) || listen(listener, 4) ||
	    getsockname(listener, (struct sockaddr*)&address, &length))
	{
		fputs("fixture_listener_failed\n", stderr);
		close(listener);
		return EXIT_FAILURE;
	}
	printf("ready %u\n", ntohs(address.sin_port));

	for (;;)
	{
		int connection = accept4(listener, NULL, NULL, SOCK_CLOEXEC);
		if (connection < 0 && errno == EINTR)
			continue;
		if (connection < 0)
			break;
		serve_peer(connection, &fixture);
	}
	close(listener);
	return EXIT_FAILURE;
}
