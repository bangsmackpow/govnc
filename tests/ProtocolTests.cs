using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Security;
using System.Net.Sockets;
using System.Security.Authentication;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Threading;
using GoVnc;

namespace GoVnc.Tests
{
    internal static class ProtocolTests
    {
        private static int passed;
        private static int failed;

        private static int Main(string[] args)
        {
            Run("Known VNC auth test vector", TestKnownAuthVector);
            Run("Incremental DEFLATE decoder (ZRLE foundation)", TestDeflateDecoder);
            Run("ZRLE encoding and persistent zlib stream", TestZrleEncoding);
            Run("3.8 None + Raw + input events", Test38NoneRawAndInput);
            Run("VNC authentication and failures", TestVncAuthentication);
            Run("Security negotiation variants (3.3/3.7/3.8)", TestSecurityVariants);
            Run("VeNCrypt/TLS: X509Vnc, X509Plain, X509None, certificates, fallback", TestVeNCrypt);
            Run("Encodings, resize, cursor, clipboard and bell", TestEncodingsAndPseudo);
            Run("Protocol error reporting", TestProtocolErrors);
            Run("Idle incremental wait does not time out", TestIdleAfterFirstUpdate);
            Run("Telemetry counters and transient error classification", TestTelemetryCountersAndTransientClassification);

            Console.WriteLine();
            Console.WriteLine("Protocol tests: " + passed + " passed, " + failed + " failed.");
            return failed == 0 ? 0 : 1;
        }

        private static void Run(string name, Action test)
        {
            Stopwatch sw = Stopwatch.StartNew();
            try
            {
                test();
                passed++;
                Console.WriteLine("PASS  " + name + " (" + sw.ElapsedMilliseconds + " ms)");
            }
            catch (Exception ex)
            {
                failed++;
                Console.WriteLine("FAIL  " + name + " (" + sw.ElapsedMilliseconds + " ms)");
                Console.WriteLine("      " + ex.GetType().Name + ": " + ex.Message);
                Console.WriteLine(ex.StackTrace);
            }
        }

        private static void Assert(bool condition, string message)
        {
            if (!condition) throw new Exception("Assertion failed: " + message);
        }

        private static void AssertEqual<T>(T expected, T actual, string what)
        {
            if (!EqualityComparer<T>.Default.Equals(expected, actual))
            {
                throw new Exception("Assertion failed: " + what + " expected <" + expected + "> but was <" + actual + ">.");
            }
        }

        private static void WaitFor(Func<bool> condition, int timeoutMs, string what)
        {
            Stopwatch sw = Stopwatch.StartNew();
            while (!condition())
            {
                if (sw.ElapsedMilliseconds > timeoutMs) throw new Exception("Timed out waiting for " + what + ".");
                Thread.Sleep(5);
            }
        }

        private static string Hex(byte[] data)
        {
            StringBuilder sb = new StringBuilder(data.Length * 2);
            for (int i = 0; i < data.Length; i++) sb.Append(data[i].ToString("x2", CultureInfo.InvariantCulture));
            return sb.ToString();
        }

        private static byte[] FromHex(string hex)
        {
            byte[] result = new byte[hex.Length / 2];
            for (int i = 0; i < result.Length; i++) result[i] = byte.Parse(hex.Substring(i * 2, 2), NumberStyles.HexNumber, CultureInfo.InvariantCulture);
            return result;
        }

        // ------------------------------------------------------------------
        // 1. Known vector for the VNC flavour of DES
        // ------------------------------------------------------------------

        private static void TestKnownAuthVector()
        {
            byte[] challenge = FromHex("0cfd6b8c5c04b3e50140b9de339e0ddb");
            byte[] expected = FromHex("44eefc4883bb95f1c082c3e298c36a4a");
            byte[] actual = VncAuth.CreateResponse("browsers", challenge);
            AssertEqual(Hex(expected), Hex(actual), "VNC auth response for password 'browsers'");

            // A second vector computed independently: password "pass" (padded with zeros)
            // is checked against the inverse operation in the mock server (DES decryption).
            byte[] challenge2 = FromHex("00112233445566778899aabbccddeeff");
            byte[] response2 = VncAuth.CreateResponse("pass", challenge2);
            Assert(MockVncServer.VerifyVncResponse("pass", challenge2, response2), "password 'pass' response should verify");
            Assert(!MockVncServer.VerifyVncResponse("wrong", challenge2, response2), "password 'wrong' should not verify");
        }

        // ------------------------------------------------------------------
        // 1b. Incremental raw DEFLATE decoder (used by ZRLE)
        // ------------------------------------------------------------------

        private static byte[] DeflateCompress(byte[] data)
        {
            using (MemoryStream compressed = new MemoryStream())
            {
                using (DeflateStream deflater = new DeflateStream(compressed, CompressionMode.Compress, true))
                {
                    deflater.Write(data, 0, data.Length);
                }
                return compressed.ToArray();
            }
        }

        private static void TestDeflateDecoder()
        {
            // Mixed data: long runs, periodic text-like data, pseudo-random bytes and sparse
            // bytes. DeflateStream picks fixed or dynamic Huffman blocks and emits matches
            // with a wide range of length/distance codes, which exercises the whole decoder.
            const int size = 180000;
            byte[] data = new byte[size];
            uint state = 0x12345678u;
            for (int i = 0; i < size; i++)
            {
                if (i < 45000) data[i] = (byte)('A' + (i % 7));
                else if (i < 90000) data[i] = (byte)((i % 251) < 128 ? 0 : 255);
                else if (i < 135000) { state = state * 1664525u + 1013904223u; data[i] = (byte)(state >> 24); }
                else data[i] = (byte)("GoVNC ZRLE test pattern 0123456789 ".IndexOf((char)(32 + (i % 32))) >= 0 ? (i % 32) + 32 : 65);
            }

            byte[] compressed = DeflateCompress(data);
            Assert(compressed.Length < data.Length, "compressed test data should be smaller than raw data");

            // Feed the compressed bytes in odd-sized pieces before reading. This verifies
            // that bit-buffer contents and unconsumed input bytes survive across Feed calls.
            DeflateDecoder decoder = new DeflateDecoder();
            int chunkPattern = 1;
            int offset = 0;
            while (offset < compressed.Length)
            {
                int take = Math.Min(chunkPattern, compressed.Length - offset);
                decoder.Feed(compressed, offset, take);
                offset += take;
                chunkPattern = (chunkPattern * 7 + 3) % 211 + 1;
            }

            byte[] decoded = new byte[size];
            decoder.ReadExact(decoded, 0, size);
            AssertEqual(Hex(data), Hex(decoded), "raw DEFLATE round-trip");

            // A small incompressible payload ensures literal-heavy blocks work too.
            byte[] random = new byte[4096];
            state = 0xDEADBEEFu;
            for (int i = 0; i < random.Length; i++) { state = state * 1664525u + 1013904223u; random[i] = (byte)(state >> 16); }
            byte[] randomCompressed = DeflateCompress(random);
            DeflateDecoder decoder2 = new DeflateDecoder();
            decoder2.Feed(randomCompressed, 0, randomCompressed.Length);
            byte[] randomDecoded = new byte[random.Length];
            decoder2.ReadExact(randomDecoded, 0, randomDecoded.Length);
            AssertEqual(Hex(random), Hex(randomDecoded), "raw DEFLATE round-trip (random data)");
        }

        // ------------------------------------------------------------------
        // 1c. ZRLE encoding: all tile subencodings, partial tiles, 64x64 tiles,
        //     and two consecutive rectangles sharing one connection-wide zlib stream
        // ------------------------------------------------------------------

        private static void AddRleLength(List<byte> buffer, int length)
        {
            int value = length - 1;
            while (value >= 255)
            {
                buffer.Add(255);
                value -= 255;
            }
            buffer.Add((byte)value);
        }

        private static void AddBgr(List<byte> buffer, byte r, byte g, byte b)
        {
            buffer.Add(b); buffer.Add(g); buffer.Add(r);
        }

        private static void FillTileLinear(byte[] buffer, int width, int height, int tileX, int tileY, int tileW, int tileH,
                                           byte r, byte g, byte b, int startPosition, int count)
        {
            for (int i = 0; i < count; i++)
            {
                int position = startPosition + i;
                int row = position / tileW;
                int col = position - row * tileW;
                if (row >= tileH) throw new Exception("test fill out of tile bounds");
                SetPixel(buffer, width, tileX + col, tileY + row, r, g, b);
            }
        }

        private static byte[] ZrleRect(int x, int y, int w, int h, byte[] tileData, bool firstZlibChunk)
        {
            List<byte> compressed = new List<byte>();
            if (firstZlibChunk) { compressed.Add(0x78); compressed.Add(0x9C); }

            // Build a valid raw DEFLATE stream out of stored blocks (BFINAL=0) and finish
            // with an empty stored block, which is exactly a Z_SYNC_FLUSH boundary.
            int offset = 0;
            while (offset < tileData.Length)
            {
                int count = Math.Min(65535, tileData.Length - offset);
                compressed.Add(0); // BFINAL=0, BTYPE=00 (stored), followed by padding to byte boundary
                compressed.Add((byte)count);
                compressed.Add((byte)(count >> 8));
                compressed.Add((byte)~count);
                compressed.Add((byte)((~count) >> 8));
                for (int i = 0; i < count; i++) compressed.Add(tileData[offset + i]);
                offset += count;
            }
            compressed.Add(0); compressed.Add(0); compressed.Add(0); compressed.Add(0xFF); compressed.Add(0xFF);

            List<byte> rect = new List<byte>();
            byte[] header = RectHeader(x, y, w, h, 16);
            rect.AddRange(header);
            AddU32(rect, (uint)compressed.Count);
            rect.AddRange(compressed);
            return rect.ToArray();
        }

        private static void TestZrleEncoding()
        {
            const int W = 160;
            const int H = 96;
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", W, H))
            {
                byte[] expected = new byte[W * H * 4];
                for (int y = 0; y < H; y++)
                {
                    for (int x = 0; x < W; x++) SetPixel(expected, W, x, y, (byte)(x * 3), (byte)(y * 5), (byte)((x + y) * 2));
                }
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, W, H, expected)));

                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "ZRLE initial frame");

                    // ---- ZRLE update 1: 130x70 rectangle at (5,4) = 3x2 tiles (64,64,2 x 64,6) ----
                    int rx = 5, ry = 4;
                    List<byte> tiles = new List<byte>();

                    // (0,0) 64x64: plain RLE (128), runs crossing rows, lengths > 255.
                    byte r0 = 11, g0 = 22, b0 = 33, r1 = 44, g1 = 55, b1 = 66;
                    tiles.Add(128);
                    AddBgr(tiles, r0, g0, b0); AddRleLength(tiles, 1000);
                    AddBgr(tiles, r1, g1, b1); AddRleLength(tiles, 3096);
                    FillTileLinear(expected, W, H, rx, ry, 64, 64, r0, g0, b0, 0, 1000);
                    FillTileLinear(expected, W, H, rx, ry, 64, 64, r1, g1, b1, 1000, 3096);

                    // (64,0) 64x64: packed palette, 2 colours (1 bit per pixel, 0xAA rows).
                    byte rA = 10, gA = 140, bA = 200, rB = 240, gB = 200, bB = 30;
                    tiles.Add(2);
                    AddBgr(tiles, rA, gA, bA); AddBgr(tiles, rB, gB, bB);
                    for (int row = 0; row < 64; row++)
                    {
                        for (int k = 0; k < 8; k++) tiles.Add(0xAA);
                        for (int col = 0; col < 64; col++)
                        {
                            // 0xAA from the MSB: index 1 at even columns, index 0 at odd columns.
                            if ((col & 1) == 0) SetPixel(expected, W, rx + 64 + col, ry + row, rB, gB, bB);
                            else SetPixel(expected, W, rx + 64 + col, ry + row, rA, gA, bA);
                        }
                    }

                    // (128,0) 2x64: packed palette, 5 colours (4 bits per pixel, 1 byte per row).
                    byte[][] palette5 = new byte[][]
                    {
                        Bgr(20, 20, 20), Bgr(60, 120, 180), Bgr(200, 60, 60), Bgr(60, 200, 90), Bgr(230, 220, 40)
                    };
                    tiles.Add(5);
                    for (int i = 0; i < 5; i++) AddBgr(tiles, palette5[i][2], palette5[i][1], palette5[i][0]);
                    for (int row = 0; row < 64; row++)
                    {
                        int i0 = row % 5;
                        int i1 = (row + 2) % 5;
                        tiles.Add((byte)((i0 << 4) | i1));
                        SetPixel(expected, W, rx + 128, ry + row, palette5[i0][2], palette5[i0][1], palette5[i0][0]);
                        SetPixel(expected, W, rx + 129, ry + row, palette5[i1][2], palette5[i1][1], palette5[i1][0]);
                    }

                    // (0,64) 64x6: palette RLE (128+paletteSize). Runs: index 0 x1, index 2 x200, index 1 x183.
                    byte[][] palette3 = new byte[][] { Bgr(250, 250, 250), Bgr(30, 80, 160), Bgr(220, 90, 40) };
                    tiles.Add(128 + 3);
                    for (int i = 0; i < 3; i++) AddBgr(tiles, palette3[i][2], palette3[i][1], palette3[i][0]);
                    tiles.Add(0); // index 0, run length 1
                    tiles.Add(0x80 | 2); AddRleLength(tiles, 200);
                    tiles.Add(0x80 | 1); AddRleLength(tiles, 183);
                    FillTileLinear(expected, W, H, rx, ry + 64, 64, 6, palette3[0][2], palette3[0][1], palette3[0][0], 0, 1);
                    FillTileLinear(expected, W, H, rx, ry + 64, 64, 6, palette3[2][2], palette3[2][1], palette3[2][0], 1, 200);
                    FillTileLinear(expected, W, H, rx, ry + 64, 64, 6, palette3[1][2], palette3[1][1], palette3[1][0], 201, 183);

                    // (64,64) 64x6: packed palette, 16 colours (4 bits per pixel, 32 bytes per row).
                    tiles.Add(16);
                    byte[][] palette16 = new byte[16][];
                    for (int i = 0; i < 16; i++)
                    {
                        palette16[i] = Bgr((byte)(16 * i), (byte)(255 - 13 * i), (byte)(40 + 9 * i));
                        AddBgr(tiles, palette16[i][2], palette16[i][1], palette16[i][0]);
                    }
                    for (int row = 0; row < 6; row++)
                    {
                        for (int k = 0; k < 32; k++)
                        {
                            int i0 = (2 * k + row) & 15;
                            int i1 = (2 * k + 1 + row) & 15;
                            tiles.Add((byte)((i0 << 4) | i1));
                            SetPixel(expected, W, rx + 64 + 2 * k, ry + 64 + row, palette16[i0][2], palette16[i0][1], palette16[i0][0]);
                            SetPixel(expected, W, rx + 64 + 2 * k + 1, ry + 64 + row, palette16[i1][2], palette16[i1][1], palette16[i1][0]);
                        }
                    }

                    // (128,64) 2x6: raw tile (subencoding 0), 2*6 CPIXELs.
                    tiles.Add(0);
                    for (int row = 0; row < 6; row++)
                    {
                        for (int col = 0; col < 2; col++)
                        {
                            byte r = (byte)(30 + row * 20 + col * 7);
                            byte g = (byte)(80 + col * 60 + row * 5);
                            byte b = (byte)(150 + row * 9 + col * 11);
                            AddBgr(tiles, r, g, b);
                            SetPixel(expected, W, rx + 128 + col, ry + 64 + row, r, g, b);
                        }
                    }

                    byte[] zrle1 = ZrleRect(rx, ry, 130, 70, tiles.ToArray(), true);
                    server.EnqueueBatch(FramebufferUpdate(zrle1));
                    WaitFor(() => h.Frames >= 2 || h.Error != null, 3000, "ZRLE update 1");
                    if (h.Error != null) throw new Exception("ZRLE update 1 failed: " + h.Error.Message, h.Error);
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "framebuffer after ZRLE update 1");
                    AssertEqual("ZRLE", h.Client.LastEncoding, "last encoding after ZRLE update 1");

                    // ---- ZRLE update 2: second rectangle in the same zlib stream, four solid tiles ----
                    int ux = 20, uy = 20;
                    List<byte> tiles2 = new List<byte>();
                    byte[][] solids = new byte[][]
                    {
                        Bgr(210, 40, 40), Bgr(40, 180, 60), Bgr(40, 80, 220), Bgr(230, 200, 30)
                    };
                    int[] tw = { 64, 6, 64, 6 };
                    int[] th = { 64, 64, 6, 6 };
                    int[] tx = { 0, 64, 0, 64 };
                    int[] ty = { 0, 0, 64, 64 };
                    for (int i = 0; i < 4; i++)
                    {
                        tiles2.Add(1);
                        AddBgr(tiles2, solids[i][2], solids[i][1], solids[i][0]);
                        FillRect(expected, W, H, ux + tx[i], uy + ty[i], tw[i], th[i], solids[i]);
                    }
                    byte[] zrle2 = ZrleRect(ux, uy, 70, 70, tiles2.ToArray(), false);
                    server.EnqueueBatch(FramebufferUpdate(zrle2));
                    WaitFor(() => h.Frames >= 3 || h.Error != null, 3000, "ZRLE update 2");
                    if (h.Error != null) throw new Exception("ZRLE update 2 failed: " + h.Error.Message, h.Error);
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "framebuffer after ZRLE update 2");
                    AssertEqual("ZRLE", h.Client.LastEncoding, "last encoding after ZRLE update 2");
                    WaitFor(() => server.FramebufferRequests.Count >= 4, 3000, "ZRLE incremental requests");
                }
            }
        }

        // ------------------------------------------------------------------
        // 2. RFB 3.8, security None, Raw framebuffer and input messages
        // ------------------------------------------------------------------

        private static void Test38NoneRawAndInput()
        {
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 32, 24))
            {
                byte[] expected = new byte[32 * 24 * 4];
                for (int y = 0; y < 24; y++)
                {
                    for (int x = 0; x < 32; x++)
                    {
                        SetPixel(expected, 32, x, y, (byte)(x * 7), (byte)(y * 9), (byte)((x + y) * 5));
                    }
                }
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 32, 24, expected)));

                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "initial frame");
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "initial framebuffer");

                    AssertEqual("RFB 003.008\n", server.ClientVersion, "client protocol version");
                    AssertEqual((int)1, server.ClientChoseSecurity, "chosen security type");
                    Assert(server.SharedFlag, "shared flag should be true by default");
                    AssertEqual((int)32, server.PixelFormatPayload[0], "requested bits-per-pixel");
                    AssertEqual((int)24, server.PixelFormatPayload[1], "requested depth");
                    AssertEqual((int)0, server.PixelFormatPayload[2], "requested endian flag");
                    AssertEqual((int)1, server.PixelFormatPayload[3], "requested true-colour flag");
                    AssertEqual(0x00FF, (server.PixelFormatPayload[4] << 8) | server.PixelFormatPayload[5], "red max");
                    AssertEqual(0x00FF, (server.PixelFormatPayload[6] << 8) | server.PixelFormatPayload[7], "green max");
                    AssertEqual(0x00FF, (server.PixelFormatPayload[8] << 8) | server.PixelFormatPayload[9], "blue max");
                    AssertEqual((int)16, server.PixelFormatPayload[10], "red shift");
                    AssertEqual((int)8, server.PixelFormatPayload[11], "green shift");
                    AssertEqual((int)0, server.PixelFormatPayload[12], "blue shift");

                    int[] expectedEncodings = new int[] { 16, 5, 1, 2, 0, -223, -239, -31001 };
                    AssertEqual(expectedEncodings.Length, server.ClientEncodings.Count, "advertised encoding count");
                    for (int i = 0; i < expectedEncodings.Length; i++)
                    {
                        AssertEqual(expectedEncodings[i], server.ClientEncodings[i], "advertised encoding " + i);
                    }

                    WaitFor(() => server.FramebufferRequests.Count >= 2, 3000, "second framebuffer request");
                    byte[] firstRequest = server.FramebufferRequests[0];
                    AssertEqual((int)0, firstRequest[0], "first request incremental flag");
                    AssertEqual(32, (firstRequest[5] << 8) | firstRequest[6], "first request width");
                    AssertEqual(24, (firstRequest[7] << 8) | firstRequest[8], "first request height");
                    byte[] secondRequest = server.FramebufferRequests[1];
                    AssertEqual((int)1, secondRequest[0], "second request incremental flag");

                    Assert(h.Client.SendKeyEvent(0x41, true), "send key down");
                    Assert(h.Client.SendKeyEvent(0x41, false), "send key up");
                    Assert(h.Client.SendPointerEvent(5, 10, 20), "send pointer");
                    Assert(h.Client.SendKeyCombo(0xFFE3, 0xFFE9, 0xFFFF), "send key combo");
                    WaitFor(() => server.KeyEvents.Count >= 8 && server.PointerEvents.Count >= 1, 2000, "input events at server");

                    AssertEqual("0401000000000041", Hex(server.KeyEvents[0]), "KeyEvent down 'A'");
                    AssertEqual("0400000000000041", Hex(server.KeyEvents[1]), "KeyEvent up 'A'");
                    AssertEqual("0505000a0014", Hex(server.PointerEvents[0]), "PointerEvent mask=5 x=10 y=20");
                    AssertEqual("040100000000ffe3", Hex(server.KeyEvents[2]), "combo Ctrl down");
                    AssertEqual("040100000000ffe9", Hex(server.KeyEvents[3]), "combo Alt down");
                    AssertEqual("040100000000ffff", Hex(server.KeyEvents[4]), "combo Delete down");
                    AssertEqual("040000000000ffff", Hex(server.KeyEvents[5]), "combo Delete up");
                    AssertEqual("040000000000ffe9", Hex(server.KeyEvents[6]), "combo Alt up");
                    AssertEqual("040000000000ffe3", Hex(server.KeyEvents[7]), "combo Ctrl up");

                    // ClientCutText (type 6): ISO-8859-1 payload sent to the server clipboard.
                    Assert(h.Client.SendClientCutText("hello\ncaf\u00e9"), "send ClientCutText");
                    WaitFor(() => server.CutTexts.Count >= 1, 2000, "ClientCutText at server");
                    AssertEqual("hello\ncaf\u00e9", server.CutTexts[0], "ClientCutText Latin-1 payload");

                    // Texts above the 1 MiB limit must be refused before anything is written.
                    string oversized = new string('x', RfbClient.MaxClipboardBytes + 1);
                    Assert(!h.Client.SendClientCutText(oversized), "oversized ClientCutText must be rejected");
                    Thread.Sleep(80);
                    AssertEqual(1, server.CutTexts.Count, "oversized ClientCutText must not reach the server");

                    Assert(h.Client.SendClientCutText("second copy"), "send second ClientCutText");
                    WaitFor(() => server.CutTexts.Count >= 2, 2000, "second ClientCutText at server");
                    AssertEqual("second copy", server.CutTexts[1], "second ClientCutText payload");
                }
            }
        }

        // ------------------------------------------------------------------
        // 3. VNC Authentication
        // ------------------------------------------------------------------

        private static void TestVncAuthentication()
        {
            // Correct password supplied directly.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2 }, "secret", 8, 8))
            {
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 8, 8, new byte[8 * 8 * 4])));
                using (Harness h = new Harness(server, "secret", true))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "frame after auth");
                    Assert(server.AuthSucceeded, "server should have accepted the password");
                }
            }

            // No password configured, so RfbClient asks the callback. The callback is told it is not a retry.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2 }, "prompted", 8, 8))
            {
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 8, 8, new byte[8 * 8 * 4])));
                bool promptRetry = true;
                int calls = 0;
                RfbClientOptions promptedOptions = null;
                using (Harness h = new Harness(server, null, false, delegate(bool retry)
                {
                    calls++;
                    promptRetry = retry;
                    return "prompted";
                }, true, 3000, delegate(RfbClientOptions o) { promptedOptions = o; }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "frame after prompted auth");
                    Assert(server.AuthSucceeded, "server should accept prompted password");
                    AssertEqual(1, calls, "prompt call count");
                    AssertEqual(false, promptRetry, "prompt retry flag");
                    // The prompted password must stay in memory on the session options so
                    // automatic reconnects can reuse it without prompting again.
                    Assert(promptedOptions != null && promptedOptions.HasPassword, "prompted password should be retained on the options");
                    AssertEqual("prompted", promptedOptions.Password, "retained VNC password");
                }
            }

            // Wrong password is reported as VncAuthenticationException with the server's reason.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2 }, "right", 8, 8))
            {
                RfbClient client = new RfbClient(OptionsFor(server, "wrong", true, null));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed.");
                }
                catch (VncAuthenticationException ex)
                {
                    Assert(ex.Message.IndexOf("Authentication failed", StringComparison.OrdinalIgnoreCase) >= 0, "auth failure message");
                    Assert(ex.Message.IndexOf("Mock authentication failed", StringComparison.OrdinalIgnoreCase) >= 0, "auth failure included server reason");
                }
                finally { client.Dispose(); }
                Assert(!server.AuthSucceeded, "server should reject wrong password");
            }

            // Password required but no password and no prompt available.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2 }, "needed", 8, 8))
            {
                RfbClient client = new RfbClient(OptionsFor(server, null, false, null));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("requires a VNC password", StringComparison.OrdinalIgnoreCase) >= 0, "missing password message");
                }
                finally { client.Dispose(); }
            }

            // Cancelling the prompt cancels the connection.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2 }, "needed", 8, 8))
            {
                RfbClient client = new RfbClient(OptionsFor(server, null, false, delegate(bool retry) { return null; }));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have been cancelled.");
                }
                catch (OperationCanceledException)
                {
                    // expected
                }
                finally { client.Dispose(); }
            }
        }

        // ------------------------------------------------------------------
        // 4. Security negotiation across protocol versions
        // ------------------------------------------------------------------

        private static RfbClientOptions OptionsFor(MockVncServer server, string password, bool hasPassword, Func<bool, string> prompt)
        {
            RfbClientOptions options = new RfbClientOptions();
            options.Host = "127.0.0.1";
            options.Port = server.Port;
            options.Password = password;
            options.HasPassword = hasPassword;
            options.PasswordPrompt = prompt;
            options.ConnectTimeoutMs = 3000;
            options.HandshakeTimeoutMs = 3000;
            return options;
        }

        private static void RunVariant(int minor, byte[] offered, bool hasPassword, string password, int expectedChosen, string expectedVersion, int expectedMinor)
        {
            using (MockVncServer server = new MockVncServer(minor, offered, password, 8, 8))
            {
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 8, 8, new byte[8 * 8 * 4])));
                using (Harness h = new Harness(server, hasPassword ? password : null, hasPassword))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "frame for variant " + minor + "/" + expectedChosen);
                    AssertEqual(expectedVersion, server.ClientVersion, "negotiated version");
                    AssertEqual(expectedChosen, server.ClientChoseSecurity, "chosen security type");
                    if (expectedChosen == 2) Assert(server.AuthSucceeded, "auth success");
                }
            }
        }

        private static void TestSecurityVariants()
        {
            RunVariant(8, new byte[] { 1, 2 }, false, "pw", 1, "RFB 003.008\n", 8);
            RunVariant(8, new byte[] { 1, 2 }, true, "pw", 2, "RFB 003.008\n", 8);
            RunVariant(7, new byte[] { 2 }, true, "pw", 2, "RFB 003.007\n", 7);
            RunVariant(7, new byte[] { 1 }, false, "pw", 1, "RFB 003.007\n", 7);
            RunVariant(3, new byte[] { 2 }, true, "pw", 2, "RFB 003.003\n", 3);
            RunVariant(3, new byte[] { 1 }, false, "pw", 1, "RFB 003.003\n", 3);
            // Unknown minor versions must fall back to 3.3.
            RunVariant(889, new byte[] { 2 }, true, "pw", 2, "RFB 003.003\n", 3);

            // Server offers only security types we do not implement.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 30, 16 }, "", 8, 8))
            {
                RfbClient client = new RfbClient(OptionsFor(server, null, false, null));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("unsupported security types", StringComparison.OrdinalIgnoreCase) >= 0, "unsupported security message");
                }
                finally { client.Dispose(); }
            }

            // 3.8 failure after security selection (count = 0) includes a reason string.
            using (MockVncServer server = new MockVncServer(8, new byte[0], "", 8, 8))
            {
                RfbClient client = new RfbClient(OptionsFor(server, null, false, null));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("no security types", StringComparison.OrdinalIgnoreCase) >= 0, "security refusal reason");
                }
                finally { client.Dispose(); }
            }
        }

        // ------------------------------------------------------------------
        // 4b. VeNCrypt 0.2 over TLS (X509Vnc / X509Plain / X509None)
        // ------------------------------------------------------------------

        private static MockVncServer NewVeNCryptServer(uint[] subtypes, string password, string expectedUser, string expectedPlainPassword)
        {
            MockVncServer server = new MockVncServer(8, new byte[] { 19 }, password, 8, 8);
            server.VeNCryptSubtypes = subtypes;
            server.ExpectedUsername = expectedUser ?? "";
            server.ExpectedPlainPassword = expectedPlainPassword ?? "";
            server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 8, 8, new byte[8 * 8 * 4])));
            return server;
        }

        private static void TestVeNCrypt()
        {
            // ---- X509Vnc (261): TLS + classic VNC password; VeNCrypt preferred over classic RFB types ----
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1, 2, 19 }, "vncpass", 8, 8))
            {
                server.VeNCryptSubtypes = new uint[] { 261, 260, 262 };
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 8, 8, new byte[8 * 8 * 4])));
                using (Harness h = new Harness(server, "vncpass", true, null, true, 5000, delegate(RfbClientOptions o)
                {
                    o.TrustedTlsFingerprint = TestCert.Sha256;
                }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 5000, "VeNCrypt X509Vnc frame");
                    AssertEqual((int)19, server.ClientChoseSecurity, "VeNCrypt should be preferred over None/VncAuth when offered");
                    Assert(server.TlsUsed, "TLS should have been negotiated");
                    AssertEqual((uint)261, server.ChosenVeNCryptSubtype, "chosen subtype should be X509Vnc");
                    Assert(server.AuthSucceeded, "VNC authentication inside TLS should succeed");
                    Assert(h.Client.IsEncrypted, "client should report an encrypted connection");
                    AssertEqual(TestCert.Sha256, h.Client.TlsFingerprint, "TLS certificate fingerprint should be recorded");
                    Assert(h.Client.SecurityDescription.IndexOf("X509Vnc", StringComparison.OrdinalIgnoreCase) >= 0, "security description should mention X509Vnc");

                    // Input and clipboard messages must flow over the TLS stream after the handshake.
                    Assert(h.Client.SendKeyEvent(0x42, true), "send key over TLS");
                    Assert(h.Client.SendKeyEvent(0x42, false), "release key over TLS");
                    Assert(h.Client.SendPointerEvent(1, 3, 4), "send pointer over TLS");
                    Assert(h.Client.SendClientCutText("tls clipboard"), "send cut text over TLS");
                    WaitFor(() => server.KeyEvents.Count >= 2 && server.PointerEvents.Count >= 1 && server.CutTexts.Count >= 1,
                            3000, "input and clipboard messages over TLS");
                    AssertEqual("0401000000000042", Hex(server.KeyEvents[0]), "KeyEvent over TLS");
                    AssertEqual("050100030004", Hex(server.PointerEvents[0]), "PointerEvent over TLS");
                    AssertEqual("tls clipboard", server.CutTexts[0], "ClientCutText over TLS");
                }
            }

            // ---- X509Plain (262): TLS + username/password; supplied credentials and server preference 260,262,261 ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 260, 262, 261 }, "", "alice", "s3cret"))
            {
                using (Harness h = new Harness(server, "s3cret", true, null, true, 5000, delegate(RfbClientOptions o)
                {
                    o.TrustedTlsFingerprint = TestCert.Sha256;
                    o.Username = "alice";
                    o.HasUsername = true;
                }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 5000, "VeNCrypt X509Plain frame");
                    AssertEqual((uint)262, server.ChosenVeNCryptSubtype, "username presence should prefer X509Plain");
                    Assert(server.AuthSucceeded, "Plain authentication inside TLS should succeed");
                    AssertEqual("alice", server.ReceivedPlainUsername, "received Plain username");
                    AssertEqual("s3cret", server.ReceivedPlainPassword, "received Plain password");
                    Assert(h.Client.IsEncrypted, "client should report TLS");
                }
            }

            // ---- X509Plain via credentials prompt ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 262 }, "", "alice", "prompted-pass"))
            {
                int promptCalls = 0;
                bool promptRetry = true;
                using (Harness h = new Harness(server, null, false, null, true, 5000, delegate(RfbClientOptions o)
                {
                    o.TrustedTlsFingerprint = TestCert.Sha256;
                    o.PlainCredentialsPrompt = delegate(bool retry)
                    {
                        promptCalls++;
                        promptRetry = retry;
                        VeNCryptCredentials credentials = new VeNCryptCredentials();
                        credentials.Username = "alice";
                        credentials.Password = "prompted-pass";
                        return credentials;
                    };
                }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 5000, "VeNCrypt X509Plain prompted frame");
                    AssertEqual(1, promptCalls, "credentials prompt call count");
                    AssertEqual(false, promptRetry, "first credentials prompt is not a retry");
                    Assert(server.AuthSucceeded, "prompted Plain credentials should authenticate");
                    AssertEqual("alice", server.ReceivedPlainUsername, "prompted Plain username");
                    AssertEqual("prompted-pass", server.ReceivedPlainPassword, "prompted Plain password");
                }
            }

            // ---- X509Plain wrong credentials: exception carries the auth method so the worker can re-prompt correctly ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 262 }, "", "alice", "right-password"))
            {
                RfbClientOptions options = OptionsFor(server, "wrong-password", true, null);
                options.Username = "alice";
                options.HasUsername = true;
                options.TrustedTlsFingerprint = TestCert.Sha256;
                options.HandshakeTimeoutMs = 5000;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed for wrong Plain credentials.");
                }
                catch (VncAuthenticationException ex)
                {
                    AssertEqual(VncAuthMethod.PlainCredentials, ex.Method, "Plain auth failure method");
                    Assert(ex.Message.IndexOf("Mock authentication failed", StringComparison.OrdinalIgnoreCase) >= 0, "Plain failure should include server reason");
                }
                finally { client.Dispose(); }
                Assert(!server.AuthSucceeded, "server should reject wrong Plain credentials");
            }

            // ---- X509None (260): TLS without inner authentication ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 260 }, "", "", ""))
            {
                using (Harness h = new Harness(server, null, false, null, true, 5000, delegate(RfbClientOptions o)
                {
                    o.TrustedTlsFingerprint = TestCert.Sha256;
                }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 5000, "VeNCrypt X509None frame");
                    AssertEqual((uint)260, server.ChosenVeNCryptSubtype, "chosen subtype should be X509None");
                    Assert(server.TlsUsed, "TLS should be negotiated for X509None");
                    Assert(h.Client.IsEncrypted, "client should report TLS");
                }
            }

            // ---- Untrusted self-signed certificate without pin or prompt fails with fingerprint ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should reject an untrusted certificate.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("not trusted", StringComparison.OrdinalIgnoreCase) >= 0, "untrusted certificate message");
                    Assert(ex.Message.Replace(":", "").IndexOf(TestCert.Sha256, StringComparison.OrdinalIgnoreCase) >= 0, "error should include the SHA-256 fingerprint");
                }
                finally { client.Dispose(); }
            }

            // ---- Certificate prompt: details are passed, accepting allows login ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                TlsCertificateInfo captured = null;
                int promptCalls = 0;
                using (Harness h = new Harness(server, "pw", true, null, true, 5000, delegate(RfbClientOptions o)
                {
                    o.CertificatePrompt = delegate(TlsCertificateInfo info)
                    {
                        captured = info;
                        promptCalls++;
                        return true;
                    };
                }))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 5000, "VeNCrypt cert-prompt frame");
                    AssertEqual(1, promptCalls, "certificate prompt call count");
                    Assert(captured != null, "certificate info should be provided");
                    AssertEqual(TestCert.Sha256, captured.FingerprintSha256, "prompted certificate fingerprint");
                    Assert(!captured.SystemTrusted, "self-signed test certificate is not system-trusted");
                    Assert(captured.PolicyErrors.Length > 0, "prompt should describe the policy problem");
                    Assert(captured.Subject.IndexOf("GoVNC Test Server", StringComparison.OrdinalIgnoreCase) >= 0, "prompt should show the certificate subject");
                    Assert(captured.NotBefore.Length > 0 && captured.NotAfter.Length > 0, "prompt should show validity dates");
                    Assert(captured.FormattedFingerprint.IndexOf(':') > 0, "formatted fingerprint should be colon-separated");
                }
            }

            // ---- Certificate prompt rejecting the certificate aborts the connection ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                options.CertificatePrompt = delegate(TlsCertificateInfo info) { return false; };
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail when the certificate is rejected.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("was not trusted", StringComparison.OrdinalIgnoreCase) >= 0, "rejected certificate message");
                }
                finally { client.Dispose(); }
            }

            // ---- Pinned fingerprint mismatch fails and names both fingerprints ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                options.TrustedTlsFingerprint = new string('A', 64);
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail on a fingerprint mismatch.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("fingerprint mismatch", StringComparison.OrdinalIgnoreCase) >= 0, "pin mismatch message");
                    Assert(ex.Message.Replace(":", "").IndexOf(TestCert.Sha256, StringComparison.OrdinalIgnoreCase) >= 0, "mismatch message should include the actual fingerprint");
                }
                finally { client.Dispose(); }
            }

            // ---- Only unsupported subtypes (anonymous TLS / SASL): reports fallback when classic RFB auth is also offered ----
            using (MockVncServer server = new MockVncServer(8, new byte[] { 2, 19 }, "classic-pass", 8, 8))
            {
                server.VeNCryptSubtypes = new uint[] { 257, 258, 259 };
                RfbClientOptions options = OptionsFor(server, "classic-pass", true, null);
                options.HandshakeTimeoutMs = 5000;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail with unsupported VeNCrypt subtypes.");
                }
                catch (VeNCryptUnavailableException ex)
                {
                    Assert(ex.FallbackAvailable, "fallback should be available when classic security was also offered");
                    Assert(ex.Message.IndexOf("unsupported VeNCrypt sub-types", StringComparison.OrdinalIgnoreCase) >= 0, "unsupported subtype message");
                    Assert(ex.Message.IndexOf("258", StringComparison.Ordinal) >= 0, "message should list offered subtypes");
                }
                finally { client.Dispose(); }
            }

            using (MockVncServer server = NewVeNCryptServer(new uint[] { 258 }, "", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, null, false, null);
                options.HandshakeTimeoutMs = 5000;
                options.TrustedTlsFingerprint = TestCert.Sha256;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail with unsupported VeNCrypt subtypes.");
                }
                catch (VeNCryptUnavailableException ex)
                {
                    Assert(!ex.FallbackAvailable, "no fallback flag when no classic security was offered");
                }
                finally { client.Dispose(); }
            }

            // ---- Server rejects version 0.2 ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                server.VeNCryptVersionAckFailure = true;
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                options.TrustedTlsFingerprint = TestCert.Sha256;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail when the server rejects version 0.2.");
                }
                catch (VeNCryptUnavailableException ex)
                {
                    Assert(ex.Message.IndexOf("rejected the VeNCrypt 0.2", StringComparison.OrdinalIgnoreCase) >= 0, "version rejection message");
                }
                finally { client.Dispose(); }
            }

            // ---- Server reports TLS session initialization failure (ack != 1) ----
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                server.VeNCryptTlsAckFailure = true;
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                options.TrustedTlsFingerprint = TestCert.Sha256;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should fail when TLS session initialization fails.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("could not initialize the TLS session", StringComparison.OrdinalIgnoreCase) >= 0, "TLS ack failure message");
                }
                finally { client.Dispose(); }
            }
        }

        // ------------------------------------------------------------------
        // 5. Encodings and pseudo-encodings
        // ------------------------------------------------------------------

        private static void TestEncodingsAndPseudo()
        {
            const int W = 48;
            const int H = 36;
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", W, H))
            {
                byte[] expected = new byte[W * H * 4];
                for (int y = 0; y < H; y++)
                {
                    for (int x = 0; x < W; x++) SetPixel(expected, W, x, y, (byte)(x * 5), (byte)(y * 6), (byte)((x ^ y) * 3));
                }
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, W, H, expected)));

                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "initial frame");
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "initial raw frame");

                    // ---- Hextile: 40x20 region at (4,2) = 3 tile columns (16,16,8) x 2 tile rows (16,4) ----
                    int hx = 4, hy = 2, hw = 40, hh = 20;
                    byte[] colA = Bgr(10, 20, 30);
                    byte[] colB = Bgr(40, 50, 60);
                    byte[] colD = Bgr(70, 80, 90);
                    byte[] colE = Bgr(100, 110, 120);
                    byte[] colF = Bgr(130, 140, 150);
                    byte[] colG = Bgr(160, 170, 180);
                    byte[] colH = Bgr(190, 200, 210);

                    List<byte> hex = new List<byte>();
                    // Tile 0 (0,0) 16x16: bg specified, fg specified, any subrects.
                    hex.Add(2 | 4 | 8); AddBytes(hex, colA); AddBytes(hex, colB); hex.Add(2);
                    hex.Add((0 << 4) | 1); hex.Add(((3 - 1) << 4) | (2 - 1));
                    hex.Add((10 << 4) | 12); hex.Add(((5 - 1) << 4) | (3 - 1));
                    FillRect(expected, W, H, hx + 0, hy + 0, 16, 16, colA);
                    FillRect(expected, W, H, hx + 0, hy + 1, 3, 2, colB);
                    FillRect(expected, W, H, hx + 10, hy + 12, 5, 3, colB);

                    // Tile 1 (16,0) 16x16: solid, carry background (flags 0).
                    hex.Add(0);
                    FillRect(expected, W, H, hx + 16, hy + 0, 16, 16, colA);

                    // Tile 2 (32,0) 8x16: carry bg and fg, one fg subrect.
                    hex.Add(8); hex.Add(1);
                    hex.Add((2 << 4) | 3); hex.Add(((4 - 1) << 4) | (5 - 1));
                    FillRect(expected, W, H, hx + 32, hy + 0, 8, 16, colA);
                    FillRect(expected, W, H, hx + 34, hy + 3, 4, 5, colB);

                    // Tile 3 (0,16) 16x4: raw tile. Also invalidates background/foreground carry-over.
                    hex.Add(1);
                    for (int row = 0; row < 4; row++)
                    {
                        for (int col = 0; col < 16; col++)
                        {
                            byte r = (byte)(40 + col * 3);
                            byte g = (byte)(70 + row * 5);
                            byte b = (byte)(90 + col + row);
                            AddBytes(hex, Bgr(r, g, b));
                            SetPixel(expected, W, hx + col, hy + 16 + row, r, g, b);
                        }
                    }

                    // Tile 4 (16,16) 16x4: bg specified, coloured subrects (carry foreground invalid afterwards).
                    hex.Add(2 | 8 | 16); AddBytes(hex, colD); hex.Add(2);
                    AddBytes(hex, colE); hex.Add((1 << 4) | 0); hex.Add(((4 - 1) << 4) | (3 - 1));
                    AddBytes(hex, colF); hex.Add((10 << 4) | 1); hex.Add(((5 - 1) << 4) | (4 - 1)); // height clipped to tile
                    FillRect(expected, W, H, hx + 16, hy + 16, 16, 4, colD);
                    FillRect(expected, W, H, hx + 17, hy + 16, 4, 3, colE);
                    // The second coloured subrectangle is 5x4 at y=1, so it is clipped to the 4-pixel-high tile.
                    FillSubRect(expected, W, H, hx + 16, hy + 16, 16, 4, hx + 26, hy + 17, 5, 4, colF);

                    // Tile 5 (32,16) 8x4: new bg, new fg, two fg subrects.
                    hex.Add(2 | 4 | 8); AddBytes(hex, colG); AddBytes(hex, colH); hex.Add(2);
                    hex.Add((0 << 4) | 0); hex.Add(((2 - 1) << 4) | (2 - 1));
                    hex.Add((4 << 4) | 1); hex.Add(((3 - 1) << 4) | (2 - 1));
                    FillRect(expected, W, H, hx + 32, hy + 16, 8, 4, colG);
                    FillRect(expected, W, H, hx + 32, hy + 16, 2, 2, colH);
                    FillRect(expected, W, H, hx + 36, hy + 17, 3, 2, colH);

                    server.EnqueueBatch(FramebufferUpdate(HextileRect(hx, hy, hw, hh, hex.ToArray())));
                    WaitFor(() => h.Frames >= 2, 3000, "hextile frame");
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "framebuffer after Hextile");
                    AssertEqual("Hextile", h.Client.LastEncoding, "last encoding after Hextile");

                    // ---- RRE ----
                    int rx = 10, ry = 22, rw = 20, rh = 10;
                    byte[] rreBg = Bgr(5, 15, 25);
                    byte[] rre1 = Bgr(55, 65, 75);
                    byte[] rre2 = Bgr(95, 105, 115);
                    byte[] rre3 = Bgr(135, 145, 155);
                    List<byte> rre = new List<byte>();
                    AddU32(rre, 3); AddBytes(rre, rreBg);
                    AddBytes(rre, rre1); AddU16(rre, 2); AddU16(rre, 1); AddU16(rre, 4); AddU16(rre, 3);
                    AddBytes(rre, rre2); AddU16(rre, 12); AddU16(rre, 4); AddU16(rre, 6); AddU16(rre, 5);
                    AddBytes(rre, rre3); AddU16(rre, 15); AddU16(rre, 6); AddU16(rre, 10); AddU16(rre, 8); // clipped to RRE rect
                    server.EnqueueBatch(FramebufferUpdate(RreRect(rx, ry, rw, rh, rre.ToArray())));
                    FillRect(expected, W, H, rx, ry, rw, rh, rreBg);
                    FillSubRect(expected, W, H, rx, ry, rw, rh, rx + 2, ry + 1, 4, 3, rre1);
                    FillSubRect(expected, W, H, rx, ry, rw, rh, rx + 12, ry + 4, 6, 5, rre2);
                    FillSubRect(expected, W, H, rx, ry, rw, rh, rx + 15, ry + 6, 10, 8, rre3);
                    WaitFor(() => h.Frames >= 3, 3000, "RRE frame");
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "framebuffer after RRE");
                    AssertEqual("RRE", h.Client.LastEncoding, "last encoding after RRE");

                    // ---- CopyRect (overlapping source and destination) ----
                    int cx = 10, cy = 8, cw = 20, ch = 12, sx = 2, sy = 4;
                    server.EnqueueBatch(FramebufferUpdate(CopyRect(cx, cy, cw, ch, sx, sy)));
                    byte[] old = (byte[])expected.Clone();
                    for (int row = 0; row < ch; row++)
                    {
                        Buffer.BlockCopy(old, ((sy + row) * W + sx) * 4, expected, ((cy + row) * W + cx) * 4, cw * 4);
                    }
                    WaitFor(() => h.Frames >= 4, 3000, "CopyRect frame");
                    AssertEqual(Hex(expected), Hex(h.Snapshot()), "framebuffer after CopyRect");
                    AssertEqual("CopyRect", h.Client.LastEncoding, "last encoding after CopyRect");

                    // ---- DesktopSize pseudo-encoding ----
                    int nw = 60, nh = 40;
                    server.EnqueueBatch(FramebufferUpdate(DesktopSizeRect(nw, nh)));
                    WaitFor(() => h.Frames >= 5, 3000, "DesktopSize frame");
                    WaitFor(() => h.Client.Width == nw && h.Client.Height == nh, 2000, "client dimensions after resize");
                    byte[] resizedExpected = new byte[nw * nh * 4];
                    for (int row = 0; row < H; row++) Buffer.BlockCopy(expected, row * W * 4, resizedExpected, row * nw * 4, W * 4);
                    AssertEqual(nw + "x" + nh, h.Client.Width + "x" + h.Client.Height, "resized dimensions");
                    AssertEqual(Hex(resizedExpected), Hex(h.Snapshot()), "framebuffer preserved after DesktopSize");

                    WaitFor(() => server.FramebufferRequests.Count >= 6, 3000, "post-resize framebuffer request");
                    byte[] resizeRequest = server.FramebufferRequests[5];
                    AssertEqual((int)0, resizeRequest[0], "post-resize request must be non-incremental");
                    AssertEqual(nw, (resizeRequest[5] << 8) | resizeRequest[6], "post-resize request width");
                    AssertEqual(nh, (resizeRequest[7] << 8) | resizeRequest[8], "post-resize request height");

                    // ---- Cursor pseudo-encoding + ServerCutText + Bell + SetColorMapEntries ----
                    // One framebuffer update can carry the cursor only; the other messages follow it on the wire.
                    byte[] cursorPixels = new byte[3 * 2 * 4];
                    SetPixel(cursorPixels, 3, 0, 0, 0x11, 0x22, 0x33);
                    SetPixel(cursorPixels, 3, 1, 0, 0x44, 0x55, 0x66);
                    SetPixel(cursorPixels, 3, 2, 0, 0x77, 0x88, 0x99);
                    SetPixel(cursorPixels, 3, 0, 1, 0xAA, 0xBB, 0xCC);
                    SetPixel(cursorPixels, 3, 1, 1, 0xDD, 0xEE, 0x0F);
                    SetPixel(cursorPixels, 3, 2, 1, 0x10, 0x20, 0x30);
                    byte[] cursorMask = new byte[] { 0xA0, 0x40 }; // row 0: 1,0,1 ; row 1: 0,1,0

                    List<byte> cut = new List<byte>();
                    cut.Add(3); cut.Add(0); cut.Add(0); cut.Add(0);
                    byte[] cutText = Encoding.GetEncoding(28591).GetBytes("caf\u00e9\nline2");
                    AddU32(cut, (uint)cutText.Length); AddBytes(cut, cutText);

                    List<byte> colorMap = new List<byte>();
                    colorMap.Add(1); colorMap.Add(0); AddU16(colorMap, 0); AddU16(colorMap, 2);
                    AddU16(colorMap, 0xFFFF); AddU16(colorMap, 0); AddU16(colorMap, 0);
                    AddU16(colorMap, 0); AddU16(colorMap, 0xFFFF); AddU16(colorMap, 0);

                    byte[] batch = Concat(
                        FramebufferUpdate(CursorRect(1, 0, 3, 2, cursorPixels, cursorMask)),
                        cut.ToArray(),
                        new byte[] { 2 }, // Bell
                        colorMap.ToArray());
                    server.EnqueueBatch(batch);

                    WaitFor(() => h.CursorEvents >= 1 && h.Bells >= 1 && h.LastClipboard != null, 3000, "cursor/clipboard/bell events");
                    CursorImage cursor = h.LastCursor;
                    AssertEqual(3, cursor.Width, "cursor width");
                    AssertEqual(2, cursor.Height, "cursor height");
                    AssertEqual(1, cursor.HotspotX, "cursor hotspot x");
                    AssertEqual(0, cursor.HotspotY, "cursor hotspot y");
                    AssertEqual("332211ff66554400998877ffccbbaa000feeddff30201000", Hex(cursor.Bgra), "cursor BGRA + alpha");
                    AssertEqual("caf\u00e9\nline2", h.LastClipboard, "clipboard Latin-1 text");
                    AssertEqual(1, h.Bells, "bell count");
                    AssertEqual("CopyRect", h.Client.LastEncoding, "cursor-only update must not change pixel encoding");

                    // The cursor update was not a resize, so the next request is incremental at the new size.
                    WaitFor(() => server.FramebufferRequests.Count >= 7, 3000, "request after cursor-only update");
                    byte[] afterCursor = server.FramebufferRequests[6];
                    AssertEqual((int)1, afterCursor[0], "request after cursor update incremental flag");
                    AssertEqual(nw, (afterCursor[5] << 8) | afterCursor[6], "request after cursor update width");
                    AssertEqual(nh, (afterCursor[7] << 8) | afterCursor[8], "request after cursor update height");

                    // ---- New full raw frame at the resized dimensions ----
                    byte[] newFrame = new byte[nw * nh * 4];
                    for (int y = 0; y < nh; y++)
                    {
                        for (int x = 0; x < nw; x++) SetPixel(newFrame, nw, x, y, (byte)(x * 4), (byte)(y * 5), (byte)(x + y + 7));
                    }
                    server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, nw, nh, newFrame)));
                    WaitFor(() => h.Frames >= 6, 3000, "final raw frame");
                    AssertEqual(Hex(newFrame), Hex(h.Snapshot()), "final frame after resize");
                    WaitFor(() => server.FramebufferRequests.Count >= 8, 3000, "request after final raw frame");
                    AssertEqual((int)1, server.FramebufferRequests[7][0], "request after raw frame incremental flag");
                }
            }
        }

        // ------------------------------------------------------------------
        // 6. Protocol error reporting
        // ------------------------------------------------------------------

        private static void TestProtocolErrors()
        {
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 8, 8))
            {
                server.InvalidGreeting = true;
                RfbClient client = new RfbClient(OptionsFor(server, null, false, null));
                try
                {
                    client.Connect();
                    throw new Exception("Connect should have failed.");
                }
                catch (VncProtocolException ex)
                {
                    Assert(ex.Message.IndexOf("valid RFB greeting", StringComparison.OrdinalIgnoreCase) >= 0, "invalid greeting message");
                }
                finally { client.Dispose(); }
            }

            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 8, 8))
            {
                server.EnqueueBatch(FramebufferUpdate(RectHeader(0, 0, 8, 8, 7))); // Tight encoding was never advertised
                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected(true);
                    WaitFor(() => h.Error != null, 3000, "protocol error");
                    Assert(h.Error is VncProtocolException, "expected VncProtocolException, got " + h.Error.GetType().Name);
                    Assert(h.Error.Message.IndexOf("unsupported framebuffer encoding 7", StringComparison.OrdinalIgnoreCase) >= 0, "unsupported encoding message");
                }
            }

            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 8, 8))
            {
                // Server closes immediately after the handshake.
                server.EnqueueBatch(new byte[0]);
                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected(true);
                    server.CloseClientNow();
                    WaitFor(() => h.Error != null, 3000, "disconnect error");
                    Assert(h.Error is VncConnectException, "expected VncConnectException, got " + h.Error.GetType().Name);
                    Assert(h.Error.Message.IndexOf("closed the connection", StringComparison.OrdinalIgnoreCase) >= 0, "closed connection message: " + h.Error.Message);
                }
            }
        }

        // ------------------------------------------------------------------
        // 7. The handshake read timeout must be lifted after the first update
        // ------------------------------------------------------------------

        private static void TestIdleAfterFirstUpdate()
        {
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 16, 16))
            {
                byte[] frame1 = new byte[16 * 16 * 4];
                for (int i = 0; i < frame1.Length; i += 4) { frame1[i] = 10; frame1[i + 1] = 20; frame1[i + 2] = 30; frame1[i + 3] = 0; }
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 16, 16, frame1)));

                // Handshake timeout is very short; after the first FramebufferUpdate the
                // client must wait indefinitely for incremental updates.
                using (Harness h = new Harness(server, null, false, null, true, 350))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "first frame before idle period");
                    Thread.Sleep(850);
                    Assert(h.Error == null, "connection should stay alive while idle: " + (h.Error == null ? "" : h.Error.Message));

                    byte[] frame2 = new byte[16 * 16 * 4];
                    for (int i = 0; i < frame2.Length; i += 4) { frame2[i] = 40; frame2[i + 1] = 50; frame2[i + 2] = 60; frame2[i + 3] = 0; }
                    server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 16, 16, frame2)));
                    WaitFor(() => h.Frames >= 2, 3000, "frame after idle period");
                    AssertEqual(Hex(frame2), Hex(h.Snapshot()), "framebuffer after idle period");
                }
            }
        }

        // ------------------------------------------------------------------
        // 8. Telemetry counters and transient error classification
        // ------------------------------------------------------------------

        private static void TestTelemetryCountersAndTransientClassification()
        {
            // Frame and byte counters, plus a server-side close that must be classified as transient.
            using (MockVncServer server = new MockVncServer(8, new byte[] { 1 }, "", 16, 16))
            {
                server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 16, 16, new byte[16 * 16 * 4])));
                using (Harness h = new Harness(server))
                {
                    h.StartAndWaitConnected();
                    WaitFor(() => h.Frames >= 1, 3000, "initial frame for counters");
                    Assert(h.Client.FrameUpdates >= 1, "FrameUpdates should count pixel updates");
                    long bytes1 = h.Client.BytesRead;
                    Assert(bytes1 >= 1024, "BytesRead should include the raw frame bytes, got " + bytes1);

                    server.EnqueueBatch(FramebufferUpdate(RawRect(0, 0, 16, 16, new byte[16 * 16 * 4])));
                    WaitFor(() => h.Frames >= 2, 3000, "second frame for counters");
                    Assert(h.Client.FrameUpdates >= 2, "FrameUpdates should increase per pixel update");
                    Assert(h.Client.BytesRead > bytes1, "BytesRead should increase after another frame");

                    server.CloseClientNow();
                    WaitFor(() => h.Error != null, 3000, "server-close error");
                    Assert(h.Error is VncConnectException, "server close should surface as VncConnectException, got " + h.Error.GetType().Name);
                    Assert(((VncConnectException)h.Error).Transient, "server-close error must be transient for auto-reconnect");
                }
            }

            // Connection refused is transient.
            int closedPort;
            TcpListener probe = new TcpListener(IPAddress.Loopback, 0);
            probe.Start();
            closedPort = ((IPEndPoint)probe.LocalEndpoint).Port;
            probe.Stop();
            RfbClientOptions refusedOptions = new RfbClientOptions();
            refusedOptions.Host = "127.0.0.1";
            refusedOptions.Port = closedPort;
            refusedOptions.ConnectTimeoutMs = 1500;
            RfbClient refusedClient = new RfbClient(refusedOptions);
            try
            {
                refusedClient.Connect();
                throw new Exception("Connect should fail on a closed port.");
            }
            catch (VncConnectException ex)
            {
                Assert(ex.Transient, "connection refused should be transient");
            }
            finally { refusedClient.Dispose(); }

            // A rejected/untrusted TLS certificate is a configuration/security error and must NOT trigger reconnect loops.
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should reject an untrusted certificate.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("not trusted", StringComparison.OrdinalIgnoreCase) >= 0, "untrusted certificate message");
                    Assert(!ex.Transient, "untrusted certificate error must not be transient");
                }
                finally { client.Dispose(); }
            }

            // TLS pin mismatch is also non-transient.
            using (MockVncServer server = NewVeNCryptServer(new uint[] { 261 }, "pw", "", ""))
            {
                RfbClientOptions options = OptionsFor(server, "pw", true, null);
                options.HandshakeTimeoutMs = 5000;
                options.TrustedTlsFingerprint = new string('A', 64);
                RfbClient client = new RfbClient(options);
                try
                {
                    client.Connect();
                    throw new Exception("Connect should reject a mismatched pin.");
                }
                catch (VncConnectException ex)
                {
                    Assert(ex.Message.IndexOf("fingerprint mismatch", StringComparison.OrdinalIgnoreCase) >= 0, "pin mismatch message");
                    Assert(!ex.Transient, "certificate fingerprint mismatch must not be transient");
                }
                finally { client.Dispose(); }
            }
        }

        // ------------------------------------------------------------------
        // Test encoding helpers
        // ------------------------------------------------------------------

        private static void SetPixel(byte[] buffer, int width, int x, int y, byte r, byte g, byte b)
        {
            int o = (y * width + x) * 4;
            buffer[o] = b; buffer[o + 1] = g; buffer[o + 2] = r; buffer[o + 3] = 0;
        }

        private static byte[] Bgr(byte r, byte g, byte b)
        {
            return new byte[] { b, g, r, 0 };
        }

        private static void FillRect(byte[] buffer, int width, int height, int x, int y, int w, int h, byte[] bgr)
        {
            for (int yy = Math.Max(0, y); yy < Math.Min(height, y + h); yy++)
            {
                for (int xx = Math.Max(0, x); xx < Math.Min(width, x + w); xx++)
                {
                    int o = (yy * width + xx) * 4;
                    buffer[o] = bgr[0]; buffer[o + 1] = bgr[1]; buffer[o + 2] = bgr[2]; buffer[o + 3] = 0;
                }
            }
        }

        private static void FillSubRect(byte[] buffer, int width, int height, int clipX, int clipY, int clipW, int clipH,
                                        int x, int y, int w, int h, byte[] bgr)
        {
            int x0 = Math.Max(clipX, x);
            int y0 = Math.Max(clipY, y);
            int x1 = Math.Min(clipX + clipW, x + w);
            int y1 = Math.Min(clipY + clipH, y + h);
            if (x1 > x0 && y1 > y0) FillRect(buffer, width, height, x0, y0, x1 - x0, y1 - y0, bgr);
        }

        private static void AddU16(List<byte> buffer, int value)
        {
            buffer.Add((byte)(value >> 8));
            buffer.Add((byte)value);
        }

        private static void AddU32(List<byte> buffer, uint value)
        {
            buffer.Add((byte)(value >> 24));
            buffer.Add((byte)(value >> 16));
            buffer.Add((byte)(value >> 8));
            buffer.Add((byte)value);
        }

        private static void AddU32(List<byte> buffer, int value)
        {
            AddU32(buffer, unchecked((uint)value));
        }

        private static void AddBytes(List<byte> buffer, byte[] data)
        {
            buffer.AddRange(data);
        }

        private static byte[] Concat(params byte[][] parts)
        {
            List<byte> all = new List<byte>();
            for (int i = 0; i < parts.Length; i++) all.AddRange(parts[i]);
            return all.ToArray();
        }

        private static byte[] FramebufferUpdate(params byte[][] rects)
        {
            List<byte> buffer = new List<byte>();
            buffer.Add(0); buffer.Add(0); AddU16(buffer, rects.Length);
            for (int i = 0; i < rects.Length; i++) AddBytes(buffer, rects[i]);
            return buffer.ToArray();
        }

        private static byte[] RectHeader(int x, int y, int w, int h, int encoding)
        {
            List<byte> buffer = new List<byte>();
            AddU16(buffer, x); AddU16(buffer, y); AddU16(buffer, w); AddU16(buffer, h); AddU32(buffer, encoding);
            return buffer.ToArray();
        }

        private static byte[] RawRect(int x, int y, int w, int h, byte[] pixels)
        {
            return Concat(RectHeader(x, y, w, h, 0), pixels);
        }

        private static byte[] CopyRect(int x, int y, int w, int h, int sourceX, int sourceY)
        {
            List<byte> payload = new List<byte>();
            AddU16(payload, sourceX); AddU16(payload, sourceY);
            return Concat(RectHeader(x, y, w, h, 1), payload.ToArray());
        }

        private static byte[] RreRect(int x, int y, int w, int h, byte[] payload)
        {
            return Concat(RectHeader(x, y, w, h, 2), payload);
        }

        private static byte[] HextileRect(int x, int y, int w, int h, byte[] payload)
        {
            return Concat(RectHeader(x, y, w, h, 5), payload);
        }

        private static byte[] DesktopSizeRect(int width, int height)
        {
            return RectHeader(0, 0, width, height, -223);
        }

        private static byte[] CursorRect(int hotspotX, int hotspotY, int width, int height, byte[] pixels, byte[] mask)
        {
            return Concat(RectHeader(hotspotX, hotspotY, width, height, -239), pixels, mask);
        }

        // ------------------------------------------------------------------
        // Test harness around RfbClient
        // ------------------------------------------------------------------

        private sealed class Harness : IDisposable
        {
            public readonly RfbClient Client;
            private readonly Thread thread;
            public Exception Error;
            public int Frames;
            public int CursorEvents;
            public CursorImage LastCursor;
            public string LastClipboard;
            public int Bells;

            public Harness(MockVncServer server, string password = null, bool hasPassword = false, Func<bool, string> prompt = null, bool shared = true, int handshakeTimeoutMs = 3000, Action<RfbClientOptions> configure = null)
            {
                RfbClientOptions options = OptionsFor(server, password, hasPassword, prompt);
                options.Shared = shared;
                options.HandshakeTimeoutMs = handshakeTimeoutMs;
                if (configure != null) configure(options);
                Client = new RfbClient(options);
                Client.FrameUpdated += delegate(RfbClient c) { Interlocked.Increment(ref Frames); };
                Client.CursorUpdated += delegate(RfbClient c, CursorImage image) { LastCursor = image; Interlocked.Increment(ref CursorEvents); };
                Client.ClipboardReceived += delegate(RfbClient c, string text) { LastClipboard = text; };
                Client.Bell += delegate(RfbClient c) { Interlocked.Increment(ref Bells); };
                thread = new Thread(delegate()
                {
                    try
                    {
                        Client.Connect();
                        Client.ReadLoop();
                    }
                    catch (Exception ex)
                    {
                        Error = ex;
                    }
                });
                thread.IsBackground = true;
            }

            public void StartAndWaitConnected(bool allowError = false)
            {
                thread.Start();
                WaitFor(delegate() { return Client.IsConnected || Error != null; }, 3000, "client connection");
                if (Error != null && !allowError) throw new Exception("Connect failed: " + Error.Message, Error);
            }

            public byte[] Snapshot()
            {
                byte[] result = null;
                Client.ReadFramebuffer(delegate(byte[] fb, int w, int h)
                {
                    result = new byte[fb.Length];
                    Buffer.BlockCopy(fb, 0, result, 0, fb.Length);
                });
                return result;
            }

            public void Dispose()
            {
                Client.Close();
                thread.Join(1000);
            }
        }

        // ------------------------------------------------------------------
        // Minimal scripted RFB server used only by the tests
        // ------------------------------------------------------------------

        private sealed class MockVncServer : IDisposable
        {
            private readonly TcpListener listener;
            private readonly Thread thread;
            private readonly object sync = new object();
            private readonly object pumpLock = new object();
            private readonly object writeLock = new object();
            private readonly Queue<byte[]> batches = new Queue<byte[]>();
            private Stream stream;
            private TcpClient client;
            private volatile bool running = true;
            private volatile bool clientClosed;
            private int sessionMinor;

            public readonly int Port;
            public readonly int Minor;
            public readonly byte[] SecurityTypes;
            public readonly string Password;
            public readonly int Width;
            public readonly int Height;
            public bool InvalidGreeting;

            // VeNCrypt test configuration (set before a client connects).
            public uint[] VeNCryptSubtypes = new uint[0];
            public bool VeNCryptVersionAckFailure;
            public bool VeNCryptTlsAckFailure;
            public string ExpectedUsername = "";
            public string ExpectedPlainPassword = "";

            public uint ChosenVeNCryptSubtype;
            public bool TlsUsed;
            public string ReceivedPlainUsername;
            public string ReceivedPlainPassword;

            public string ClientVersion;
            public int ClientChoseSecurity = -1;
            public bool AuthSucceeded;
            public bool SharedFlag;
            public byte[] PixelFormatPayload;
            public readonly List<int> ClientEncodings = new List<int>();
            public readonly List<byte[]> FramebufferRequests = new List<byte[]>();
            public readonly List<byte[]> KeyEvents = new List<byte[]>();
            public readonly List<byte[]> PointerEvents = new List<byte[]>();
            public readonly List<string> CutTexts = new List<string>();
            public readonly List<string> Log = new List<string>();

            private static readonly byte[] FixedChallenge = new byte[]
            {
                0x0c, 0xfd, 0x6b, 0x8c, 0x5c, 0x04, 0xb3, 0xe5,
                0x01, 0x40, 0xb9, 0xde, 0x33, 0x9e, 0x0d, 0xdb
            };

            public MockVncServer(int minor, byte[] securityTypes, string password, int width, int height)
            {
                Minor = minor;
                SecurityTypes = securityTypes;
                Password = password ?? "";
                Width = width;
                Height = height;
                listener = new TcpListener(IPAddress.Loopback, 0);
                listener.Start();
                Port = ((IPEndPoint)listener.LocalEndpoint).Port;
                thread = new Thread(Loop);
                thread.IsBackground = true;
                thread.Start();
            }

            public void EnqueueBatch(byte[] batch)
            {
                lock (sync) batches.Enqueue(batch);
                Pump();
            }

            public void CloseClientNow()
            {
                clientClosed = true;
                try { if (stream != null) stream.Close(); } catch (Exception) { }
                try { if (client != null) client.Close(); } catch (Exception) { }
            }

            private void Pump()
            {
                lock (pumpLock)
                {
                    while (true)
                    {
                        byte[] batch;
                        lock (sync)
                        {
                            if (stream == null || batches.Count == 0) return;
                            batch = batches.Dequeue();
                        }
                        Send(batch);
                    }
                }
            }

            private void Send(byte[] data)
            {
                lock (writeLock)
                {
                    Stream s = stream;
                    if (s == null) return;
                    s.Write(data, 0, data.Length);
                    s.Flush();
                }
            }

            private void SendU32(uint value)
            {
                Send(new byte[] { (byte)(value >> 24), (byte)(value >> 16), (byte)(value >> 8), (byte)value });
            }

            private void SendString(string text)
            {
                byte[] data = Encoding.GetEncoding(28591).GetBytes(text);
                List<byte> buffer = new List<byte>();
                AddU32(buffer, (uint)data.Length);
                AddBytes(buffer, data);
                Send(buffer.ToArray());
            }

            private void Loop()
            {
                try
                {
                    TcpClient c = listener.AcceptTcpClient();
                    c.NoDelay = true;
                    lock (sync) { client = c; stream = c.GetStream(); }
                    RfbReader r = new RfbReader(stream);

                    if (InvalidGreeting) Send(Encoding.ASCII.GetBytes("HELLO WORLD\n"));
                    else Send(Encoding.ASCII.GetBytes("RFB 003." + Minor.ToString("000", CultureInfo.InvariantCulture) + "\n"));

                    ClientVersion = Encoding.ASCII.GetString(r.ReadBytes(12));
                    int requestedMinor = 3;
                    if (ClientVersion.Length == 12)
                    {
                        int parsed;
                        if (Int32.TryParse(ClientVersion.Substring(8, 3), NumberStyles.None, CultureInfo.InvariantCulture, out parsed) &&
                            (parsed == 7 || parsed == 8)) requestedMinor = parsed;
                    }
                    sessionMinor = requestedMinor;

                    if (sessionMinor == 3)
                    {
                        int security = SecurityTypes.Length > 0 ? SecurityTypes[0] : 0;
                        ClientChoseSecurity = security;
                        SendU32((uint)security);
                        if (security == 0)
                        {
                            SendString("no security types");
                            return;
                        }
                        if (security == 2 && !DoAuth(r)) return;
                        if (security == 19 && !DoVeNCrypt(ref r)) return;
                    }
                    else
                    {
                        if (SecurityTypes.Length == 0)
                        {
                            Send(new byte[] { 0 });
                            SendString("no security types");
                            return;
                        }
                        byte[] offered = new byte[1 + SecurityTypes.Length];
                        offered[0] = (byte)SecurityTypes.Length;
                        Buffer.BlockCopy(SecurityTypes, 0, offered, 1, SecurityTypes.Length);
                        Send(offered);

                        int chosen = r.ReadU8();
                        ClientChoseSecurity = chosen;
                        if (chosen == 1)
                        {
                            if (sessionMinor == 8) SendU32(0);
                        }
                        else if (chosen == 2)
                        {
                            if (!DoAuth(r)) return;
                        }
                        else if (chosen == 19)
                        {
                            if (!DoVeNCrypt(ref r)) return;
                        }
                        else
                        {
                            Log.Add("Client chose unexpected security type " + chosen);
                            return;
                        }
                    }

                    SharedFlag = r.ReadU8() != 0;

                    // ServerInit with an intentionally different native format (16bpp RGB565).
                    List<byte> init = new List<byte>();
                    AddU16(init, Width); AddU16(init, Height);
                    byte[] nativeFormat = new byte[] { 16, 16, 0, 1, 0, 31, 0, 63, 0, 31, 11, 5, 0, 0, 0, 0 };
                    AddBytes(init, nativeFormat);
                    byte[] name = Encoding.ASCII.GetBytes("Mock VNC");
                    AddU32(init, (uint)name.Length); AddBytes(init, name);
                    Send(init.ToArray());

                    while (running)
                    {
                        int type = r.ReadU8();
                        if (type == 0)
                        {
                            r.ReadBytes(3);
                            byte[] pf = r.ReadBytes(16);
                            lock (sync) PixelFormatPayload = pf;
                        }
                        else if (type == 2)
                        {
                            r.ReadU8();
                            int count = r.ReadU16();
                            int[] encodings = new int[count];
                            for (int i = 0; i < count; i++) encodings[i] = r.ReadS32();
                            lock (sync) ClientEncodings.AddRange(encodings);
                        }
                        else if (type == 3)
                        {
                            byte[] payload = r.ReadBytes(9);
                            lock (sync) FramebufferRequests.Add(payload);
                            Pump();
                        }
                        else if (type == 4)
                        {
                            byte[] rest = r.ReadBytes(7);
                            // Store the complete message for easy comparison.
                            byte[] full = new byte[8];
                            full[0] = 4;
                            Buffer.BlockCopy(rest, 0, full, 1, 7);
                            lock (sync) KeyEvents.Add(full);
                        }
                        else if (type == 5)
                        {
                            byte[] rest = r.ReadBytes(5);
                            byte[] full = new byte[6];
                            full[0] = 5;
                            Buffer.BlockCopy(rest, 0, full, 1, 5);
                            lock (sync) PointerEvents.Add(full);
                        }
                        else if (type == 6)
                        {
                            r.Skip(3);
                            uint length = r.ReadU32();
                            if (length > 2 * 1024 * 1024) throw new IOException("ClientCutText too large for test server");
                            byte[] data = r.ReadBytes((int)length);
                            lock (sync) CutTexts.Add(Encoding.GetEncoding(28591).GetString(data));
                        }
                        else
                        {
                            lock (sync) Log.Add("Unknown client message " + type);
                        }
                    }
                }
                catch (Exception ex)
                {
                    if (running && !clientClosed) lock (sync) Log.Add("Server loop ended: " + ex.Message);
                }
            }

            private bool DoVeNCrypt(ref RfbReader r)
            {
                if (VeNCryptSubtypes == null || VeNCryptSubtypes.Length == 0)
                {
                    Log.Add("No VeNCrypt subtypes configured");
                    return false;
                }

                // Server offers 0.2; client picks; server acks 0 for success.
                Send(new byte[] { 0, 2 });
                byte[] clientVersion = r.ReadBytes(2);
                if (clientVersion[0] != 0 || clientVersion[1] != 2)
                {
                    Send(new byte[] { 0xFF });
                    return false;
                }
                Send(new byte[] { (byte)(VeNCryptVersionAckFailure ? 1 : 0) });
                if (VeNCryptVersionAckFailure) return false;

                List<byte> list = new List<byte>();
                list.Add((byte)VeNCryptSubtypes.Length);
                for (int i = 0; i < VeNCryptSubtypes.Length; i++) AddU32(list, VeNCryptSubtypes[i]);
                Send(list.ToArray());

                uint chosen = r.ReadU32();
                ChosenVeNCryptSubtype = chosen;
                bool offered = false;
                for (int i = 0; i < VeNCryptSubtypes.Length; i++) if (VeNCryptSubtypes[i] == chosen) offered = true;
                if (!offered) return false;

                // TLS/X509 confirmation: 1 = proceed, then TLS handshake.
                Send(new byte[] { (byte)(VeNCryptTlsAckFailure ? 0 : 1) });
                if (VeNCryptTlsAckFailure) return false;

                SslStream ssl = new SslStream(stream, true);
                ssl.AuthenticateAsServer(TestCert.Load(), false, SslProtocols.Tls12, false);
                lock (sync) stream = ssl;
                r = new RfbReader(ssl);
                TlsUsed = true;

                if (chosen == 260) // X509None: TLS established, then SecurityResult OK.
                {
                    SendU32(0);
                    return true;
                }
                if (chosen == 261) // X509Vnc
                {
                    return DoAuth(r);
                }
                if (chosen == 262) // X509Plain
                {
                    return DoPlainAuth(r);
                }
                Log.Add("Unexpected VeNCrypt subtype chosen " + chosen);
                return false;
            }

            private bool DoPlainAuth(RfbReader r)
            {
                uint usernameLength = r.ReadU32();
                uint passwordLength = r.ReadU32();
                if (usernameLength > 1024 || passwordLength > 1024) return false;
                ReceivedPlainUsername = Encoding.UTF8.GetString(r.ReadBytes((int)usernameLength));
                ReceivedPlainPassword = Encoding.UTF8.GetString(r.ReadBytes((int)passwordLength));
                bool ok = ReceivedPlainUsername == ExpectedUsername && ReceivedPlainPassword == ExpectedPlainPassword;
                AuthSucceeded = ok;
                SendU32(ok ? 0u : 1u);
                if (!ok && sessionMinor == 8) SendString("Mock authentication failed");
                return ok;
            }

            private bool DoAuth(RfbReader r)
            {
                Send(FixedChallenge);
                byte[] response = r.ReadBytes(16);
                bool ok = VerifyVncResponse(Password, FixedChallenge, response);
                AuthSucceeded = ok;
                SendU32(ok ? 0u : 1u);
                if (!ok && sessionMinor == 8) SendString("Mock authentication failed");
                return ok;
            }

            public static bool VerifyVncResponse(string password, byte[] challenge, byte[] response)
            {
                byte[] passwordBytes = Encoding.GetEncoding(28591).GetBytes(password ?? "");
                byte[] plainKey = new byte[8];
                Buffer.BlockCopy(passwordBytes, 0, plainKey, 0, Math.Min(8, passwordBytes.Length));
                byte[] key = new byte[8];
                for (int i = 0; i < 8; i++) key[i] = ReverseBits(plainKey[i]);
                using (DESCryptoServiceProvider des = new DESCryptoServiceProvider())
                {
                    des.Mode = CipherMode.ECB;
                    des.Padding = PaddingMode.None;
                    des.Key = key;
                    des.IV = new byte[8];
                    using (ICryptoTransform decryptor = des.CreateDecryptor())
                    {
                        byte[] plain = decryptor.TransformFinalBlock(response, 0, response.Length);
                        if (plain.Length != challenge.Length) return false;
                        for (int i = 0; i < plain.Length; i++) if (plain[i] != challenge[i]) return false;
                        return true;
                    }
                }
            }

            private static byte ReverseBits(byte value)
            {
                int x = value;
                int result = 0;
                for (int i = 0; i < 8; i++) { result = (result << 1) | (x & 1); x >>= 1; }
                return (byte)result;
            }

            public void Dispose()
            {
                running = false;
                CloseClientNow();
                try { listener.Stop(); } catch (Exception) { }
                thread.Join(1000);
            }
        }
    }
}
