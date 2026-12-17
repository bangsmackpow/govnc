using System;
using System.Collections.Generic;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.Drawing.Text;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Security;
using System.Net.Sockets;
using System.Runtime.InteropServices;
using System.Security.Authentication;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Threading;

namespace GoVnc.Tests
{
    /// <summary>
    /// Stand-alone demo/visual-test VNC server (RFB 3.8, None / VNC password /
    /// VeNCrypt X509Vnc / X509Plain, ZRLE full frames, Raw incremental updates,
    /// Cursor pseudo-encoding). Renders a synthetic desktop with GDI+ and logs
    /// key / pointer / clipboard input.
    /// </summary>
    internal static class VisualMockServer
    {
        private sealed class Options
        {
            public int Port = 5911;
            public int Width = 1024;
            public int Height = 640;
            public bool UseVncAuth;
            public bool UseVeNCrypt;
            public bool UseVeNCryptPlain;
            public string Password = "secret";
            public string Username = "alice";
            public string Mode = "none";
            public string SendClipboard;
            public uint[] VeNCryptSubtypes;
            public int DropAfterMs;
        }

        private static int Main(string[] args)
        {
            Options options = new Options();
            for (int i = 0; i < args.Length; i++)
            {
                string arg = args[i];
                if (arg == "--port" && i + 1 < args.Length) options.Port = Int32.Parse(args[++i], CultureInfo.InvariantCulture);
                else if (arg == "--width" && i + 1 < args.Length) options.Width = Int32.Parse(args[++i], CultureInfo.InvariantCulture);
                else if (arg == "--height" && i + 1 < args.Length) options.Height = Int32.Parse(args[++i], CultureInfo.InvariantCulture);
                else if (arg == "--security" && i + 1 < args.Length) options.Mode = args[++i].ToLowerInvariant();
                else if (arg == "--password" && i + 1 < args.Length) options.Password = args[++i];
                else if (arg == "--username" && i + 1 < args.Length) options.Username = args[++i];
                else if (arg == "--vencrypt-subtypes" && i + 1 < args.Length)
                {
                    List<uint> subtypes = new List<uint>();
                    string[] parts = args[++i].Split(new char[] { ',' }, StringSplitOptions.RemoveEmptyEntries);
                    for (int p = 0; p < parts.Length; p++) subtypes.Add(UInt32.Parse(parts[p].Trim(), CultureInfo.InvariantCulture));
                    options.VeNCryptSubtypes = subtypes.ToArray();
                }
                else if (arg == "--clipboard" && i + 1 < args.Length) options.SendClipboard = args[++i];
                else if (arg == "--drop-after" && i + 1 < args.Length) options.DropAfterMs = Int32.Parse(args[++i], CultureInfo.InvariantCulture);
                else if (arg == "--help")
                {
                    Console.WriteLine("GoVncMockServer [--port 5911] [--width 1024] [--height 640] [--security none|vnc|vencrypt|vencrypt-plain] [--password secret] [--username alice] [--vencrypt-subtypes 261,262,260] [--clipboard text] [--drop-after ms]");
                    return 0;
                }
            }
            options.UseVncAuth = options.Mode == "vnc" || options.Mode == "vncauth";
            options.UseVeNCrypt = options.Mode == "vencrypt" || options.Mode == "vencrypt-plain";
            options.UseVeNCryptPlain = options.Mode == "vencrypt-plain";
            if (options.UseVeNCrypt && (options.VeNCryptSubtypes == null || options.VeNCryptSubtypes.Length == 0))
            {
                options.VeNCryptSubtypes = options.UseVeNCryptPlain ? new uint[] { 262 } : new uint[] { 261, 262, 260 };
            }

            TcpListener listener = new TcpListener(IPAddress.Loopback, options.Port);
            listener.Start();
            Console.WriteLine("LISTENING port=" + options.Port + " security=" + options.Mode +
                              " size=" + options.Width + "x" + options.Height);
            Console.Out.Flush();

            try
            {
                int connectionNumber = 0;
                while (true)
                {
                    TcpClient client = listener.AcceptTcpClient();
                    client.NoDelay = true;
                    connectionNumber++;
                    Console.WriteLine("CLIENT connected#" + connectionNumber);
                    Console.Out.Flush();
                    // --drop-after only drops the first connection so reconnect tests can succeed on the retry.
                    Session session = new Session(client, options, connectionNumber == 1);
                    try
                    {
                        session.Run();
                    }
                    catch (Exception ex)
                    {
                        if (!session.DroppedForTest)
                        {
                            Console.WriteLine("SESSION error: " + ex.Message);
                            Console.Out.Flush();
                        }
                    }
                    finally
                    {
                        session.Close();
                    }
                    Console.WriteLine("CLIENT disconnected");
                    Console.Out.Flush();
                }
            }
            finally
            {
                listener.Stop();
            }
        }

        private sealed class Session
        {
            private readonly TcpClient tcp;
            private readonly Options options;
            private readonly bool allowDrop;
            private Stream stream;
            private RfbReader reader;
            private System.Threading.Timer dropTimer;
            private volatile bool droppedForTest;
            private readonly DemoRenderer renderer;
            private readonly object writeLock = new object();
            private readonly object requestLock = new object();
            private readonly AutoResetEvent requestEvent = new AutoResetEvent(false);
            private readonly byte[] cursorMessage;

            private volatile bool running = true;
            private Thread writerThread;
            private bool hasRequest;
            private int requestIncremental;
            private int requestX, requestY, requestWidth, requestHeight;
            private byte[] screen;

            public bool DroppedForTest { get { return droppedForTest; } }

            public Session(TcpClient tcp, Options options, bool allowDrop)
            {
                this.tcp = tcp;
                this.options = options;
                this.allowDrop = allowDrop;
                NetworkStream network = tcp.GetStream();
                network.ReadTimeout = Timeout.Infinite;
                stream = network;
                reader = new RfbReader(stream);
                renderer = new DemoRenderer(options.Width, options.Height, options.UseVeNCrypt, options.UseVeNCryptPlain);
                cursorMessage = BuildCursorMessage();
            }

            public void Run()
            {
                if (!DoHandshake())
                {
                    return;
                }

                int sharedFlag = reader.ReadU8();
                Console.WriteLine("CLIENT init shared=" + sharedFlag);
                Console.Out.Flush();

                Send(BuildServerInit());

                writerThread = new Thread(WriterLoop);
                writerThread.IsBackground = true;
                writerThread.Start();

                while (running)
                {
                    int type = reader.ReadU8();
                    if (type == 0)
                    {
                        reader.Skip(3);
                        byte[] pf = reader.ReadBytes(16);
                        Console.WriteLine("CLIENT SetPixelFormat bpp=" + pf[0] + " depth=" + pf[1] + " bigEndian=" + pf[2] + " trueColor=" + pf[3]);
                        Console.Out.Flush();
                    }
                    else if (type == 2)
                    {
                        reader.ReadU8();
                        int count = reader.ReadU16();
                        StringBuilder encodings = new StringBuilder();
                        for (int i = 0; i < count; i++)
                        {
                            int encoding = reader.ReadS32();
                            if (i > 0) encodings.Append(',');
                            encodings.Append(encoding.ToString(CultureInfo.InvariantCulture));
                        }
                        Console.WriteLine("CLIENT SetEncodings " + encodings);
                        Console.Out.Flush();
                    }
                    else if (type == 3)
                    {
                        int incremental = reader.ReadU8();
                        int x = reader.ReadU16();
                        int y = reader.ReadU16();
                        int w = reader.ReadU16();
                        int h = reader.ReadU16();
                        lock (requestLock)
                        {
                            hasRequest = true;
                            requestIncremental = incremental;
                            requestX = x; requestY = y; requestWidth = w; requestHeight = h;
                        }
                        requestEvent.Set();
                    }
                    else if (type == 4)
                    {
                        int down = reader.ReadU8();
                        reader.Skip(2);
                        uint keysym = reader.ReadU32();
                        Console.WriteLine("KEY down=" + down + " keysym=0x" + keysym.ToString("x8", CultureInfo.InvariantCulture));
                        Console.Out.Flush();
                    }
                    else if (type == 5)
                    {
                        int mask = reader.ReadU8();
                        int x = reader.ReadU16();
                        int y = reader.ReadU16();
                        Console.WriteLine("POINTER mask=" + mask + " x=" + x + " y=" + y);
                        Console.Out.Flush();
                    }
                    else if (type == 6)
                    {
                        reader.Skip(3);
                        uint length = reader.ReadU32();
                        if (length > 2 * 1024 * 1024) throw new IOException("Clipboard text too large");
                        byte[] data = reader.ReadBytes((int)length);
                        Console.WriteLine("CLIENT CutText length=" + length + " base64=" + Convert.ToBase64String(data));
                        Console.Out.Flush();
                    }
                    else
                    {
                        Console.WriteLine("CLIENT unknown message " + type);
                        Console.Out.Flush();
                        break;
                    }
                }
            }

            private bool DoHandshake()
            {
                Send(Encoding.ASCII.GetBytes("RFB 003.008\n"));
                string clientVersion = Encoding.ASCII.GetString(reader.ReadBytes(12));
                Console.WriteLine("CLIENT version " + clientVersion.Trim());
                Console.Out.Flush();

                byte[] offered;
                if (options.UseVeNCryptPlain) offered = new byte[] { 1, 19 };
                else if (options.UseVeNCrypt) offered = new byte[] { 2, 2, 19 }; // VncAuth + VeNCrypt
                else if (options.UseVncAuth) offered = new byte[] { 1, 2 };
                else offered = new byte[] { 1, 1 };
                Send(offered);

                int chosen = reader.ReadU8();
                Console.WriteLine("CLIENT chose security " + chosen);
                Console.Out.Flush();
                if (chosen == 19)
                {
                    if (!options.UseVeNCrypt) return false;
                    return DoVeNCrypt();
                }
                if (chosen == 2)
                {
                    return DoVncAuth();
                }
                if (chosen == 1)
                {
                    SendU32(0);
                    return true;
                }
                return false;
            }

            private bool DoVncAuth()
            {
                byte[] challenge = new byte[16];
                using (RNGCryptoServiceProvider rng = new RNGCryptoServiceProvider()) rng.GetBytes(challenge);
                Send(challenge);
                byte[] response = reader.ReadBytes(16);
                bool ok = VerifyVncResponse(options.Password, challenge, response);
                Console.WriteLine("AUTH " + (ok ? "ok" : "failed"));
                Console.Out.Flush();
                SendU32(ok ? 0u : 1u);
                if (!ok) SendString("Invalid VNC password");
                return ok;
            }

            private bool DoPlainAuth()
            {
                uint usernameLength = reader.ReadU32();
                uint passwordLength = reader.ReadU32();
                if (usernameLength > 1024 || passwordLength > 1024) return false;
                string username = Encoding.UTF8.GetString(reader.ReadBytes((int)usernameLength));
                string password = Encoding.UTF8.GetString(reader.ReadBytes((int)passwordLength));
                bool ok = username == options.Username && password == options.Password;
                Console.WriteLine("PLAIN AUTH " + (ok ? "ok" : "failed") + " user=" + username);
                Console.Out.Flush();
                SendU32(ok ? 0u : 1u);
                if (!ok) SendString("Invalid username or password");
                return ok;
            }

            private bool DoVeNCrypt()
            {
                // VeNCrypt 0.2 negotiation.
                Send(new byte[] { 0, 2 });
                byte[] clientVersion = reader.ReadBytes(2);
                if (clientVersion[0] != 0 || clientVersion[1] != 2) { Send(new byte[] { 0xFF }); return false; }
                Send(new byte[] { 0 });

                List<byte> list = new List<byte>();
                list.Add((byte)options.VeNCryptSubtypes.Length);
                for (int i = 0; i < options.VeNCryptSubtypes.Length; i++) AddU32(list, options.VeNCryptSubtypes[i]);
                Send(list.ToArray());

                uint chosen = reader.ReadU32();
                Console.WriteLine("VENCRYPT subtype=" + chosen);
                Console.Out.Flush();
                bool supported = false;
                for (int i = 0; i < options.VeNCryptSubtypes.Length; i++) if (options.VeNCryptSubtypes[i] == chosen) supported = true;
                if (!supported) return false;

                // TLS session confirmation, then the TLS handshake.
                Send(new byte[] { 1 });
                SslStream ssl = new SslStream(stream, false);
                ssl.AuthenticateAsServer(TestCert.Load(), false, SslProtocols.Tls12, false);
                lock (writeLock) { stream = ssl; }
                reader = new RfbReader(ssl);
                Console.WriteLine("TLS established " + ssl.SslProtocol + " " + ssl.CipherAlgorithm);
                Console.Out.Flush();

                if (chosen == 260) // X509None
                {
                    SendU32(0);
                    return true;
                }
                if (chosen == 261) // X509Vnc
                {
                    return DoVncAuth();
                }
                if (chosen == 262) // X509Plain
                {
                    return DoPlainAuth();
                }
                return false;
            }

            private byte[] BuildServerInit()
            {
                List<byte> data = new List<byte>();
                AddU16(data, options.Width);
                AddU16(data, options.Height);
                data.Add(32); // bits per pixel
                data.Add(24); // depth
                data.Add(0);  // little endian
                data.Add(1);  // true colour
                AddU16(data, 255); AddU16(data, 255); AddU16(data, 255);
                data.Add(16); data.Add(8); data.Add(0);
                data.Add(0); data.Add(0); data.Add(0);
                byte[] name = Encoding.ASCII.GetBytes("GoVNC Demo Desktop");
                AddU32(data, (uint)name.Length);
                data.AddRange(name);
                return data.ToArray();
            }

            private void WriterLoop()
            {
                DateTime nextChange = DateTime.UtcNow.AddMilliseconds(160);
                int phase = 0;
                try
                {
                    while (running)
                    {
                        requestEvent.WaitOne(20);
                        if (!running) break;

                        bool haveRequest;
                        int incremental, x, y, w, h;
                        lock (requestLock)
                        {
                            haveRequest = hasRequest;
                            incremental = requestIncremental;
                            x = requestX; y = requestY; w = requestWidth; h = requestHeight;
                        }
                        if (!haveRequest) continue;

                        if (incremental == 0)
                        {
                            screen = renderer.Render(DateTime.Now, phase);
                            byte[] full = BuildZrleUpdate(screen, options.Width, options.Height);
                            byte[] cutMessage = BuildServerCutText(options.SendClipboard);
                            byte[] payload = cutMessage == null ? Concat(full, cursorMessage) : Concat(Concat(full, cursorMessage), cutMessage);
                            // Clear the request before sending: the client can request its next
                            // update immediately after receiving this one, and must not be lost.
                            lock (requestLock) { hasRequest = false; }
                            Send(payload);
                            Console.WriteLine("SERVER full update (ZRLE + Cursor" + (cutMessage == null ? "" : " + Clipboard") + ") bytes=" + payload.Length);
                            Console.Out.Flush();
                            if (allowDrop && options.DropAfterMs > 0 && dropTimer == null)
                            {
                                dropTimer = new System.Threading.Timer(delegate { DropConnectionForTest(); }, null,
                                                                      options.DropAfterMs, Timeout.Infinite);
                            }
                            nextChange = DateTime.UtcNow.AddMilliseconds(140);
                        }
                        else
                        {
                            if (DateTime.UtcNow < nextChange) continue;
                            if (x != 0 || y != 0 || w != options.Width || h != options.Height)
                            {
                                // The client always asks for the full framebuffer.
                            }
                            phase++;
                            byte[] next = renderer.Render(DateTime.Now, phase);
                            byte[] update = BuildIncrementalUpdate(screen, next, options.Width, options.Height, 64);
                            screen = next;
                            lock (requestLock) { hasRequest = false; }
                            if (update != null)
                            {
                                Send(update);
                                Console.WriteLine("SERVER incremental raw blocks bytes=" + update.Length);
                                Console.Out.Flush();
                            }
                            nextChange = DateTime.UtcNow.AddMilliseconds(140);
                        }
                    }
                }
                catch (Exception ex)
                {
                    if (running)
                    {
                        Console.WriteLine("WRITER error: " + ex.Message);
                        Console.Out.Flush();
                    }
                    running = false;
                }
            }

            private void Send(byte[] data)
            {
                lock (writeLock)
                {
                    stream.Write(data, 0, data.Length);
                    stream.Flush();
                }
            }

            private void SendU32(uint value)
            {
                Send(new byte[] { (byte)(value >> 24), (byte)(value >> 16), (byte)(value >> 8), (byte)value });
            }

            private void SendString(string text)
            {
                byte[] bytes = Encoding.ASCII.GetBytes(text);
                List<byte> buffer = new List<byte>();
                AddU32(buffer, (uint)bytes.Length);
                buffer.AddRange(bytes);
                Send(buffer.ToArray());
            }

            private void DropConnectionForTest()
            {
                droppedForTest = true;
                Console.WriteLine("SERVER dropping connection for reconnect test");
                Console.Out.Flush();
                running = false;
                try { lock (writeLock) { stream.Close(); } } catch (Exception) { }
                try { tcp.Close(); } catch (Exception) { }
                requestEvent.Set();
            }

            public void Close()
            {
                running = false;
                requestEvent.Set();
                try { if (dropTimer != null) dropTimer.Dispose(); } catch (Exception) { }
                try { stream.Close(); } catch (Exception) { }
                try { tcp.Close(); } catch (Exception) { }
                if (writerThread != null) writerThread.Join(500);
                requestEvent.Close();
                renderer.Dispose();
            }

            // ---- ZRLE full frame using raw 64x64 tiles in a sync-flushed stored-block zlib stream ----
            // This is deliberately simple: it exercises the real client's ZRLE path end to end
            // without needing a zlib compressor in the mock server.
            private static byte[] BuildZrleUpdate(byte[] pixels, int width, int height)
            {
                const int tileSize = 64;
                List<byte> tileData = new List<byte>(width * height * 3 + 4096);
                for (int ty = 0; ty < height; ty += tileSize)
                {
                    int th = Math.Min(tileSize, height - ty);
                    for (int tx = 0; tx < width; tx += tileSize)
                    {
                        int tw = Math.Min(tileSize, width - tx);
                        tileData.Add(0); // raw tile: 3-byte CPIXELs (B, G, R)
                        for (int row = 0; row < th; row++)
                        {
                            int rowOffset = ((ty + row) * width + tx) * 4;
                            for (int col = 0; col < tw; col++)
                            {
                                int o = rowOffset + col * 4;
                                tileData.Add(pixels[o]);
                                tileData.Add(pixels[o + 1]);
                                tileData.Add(pixels[o + 2]);
                            }
                        }
                    }
                }

                byte[] zlib = WrapStoredZlib(tileData.ToArray(), true);
                List<byte> data = new List<byte>(zlib.Length + 32);
                data.Add(0); data.Add(0); AddU16(data, 1); // FramebufferUpdate, 1 rectangle
                AddU16(data, 0); AddU16(data, 0); AddU16(data, width); AddU16(data, height);
                AddS32(data, 16); // ZRLE
                AddU32(data, (uint)zlib.Length);
                data.AddRange(zlib);
                return data.ToArray();
            }

            private static byte[] WrapStoredZlib(byte[] tileData, bool includeZlibHeader)
            {
                const int maxBlock = 65535;
                List<byte> data = new List<byte>(tileData.Length + (tileData.Length / maxBlock + 2) * 5 + 8);
                if (includeZlibHeader) { data.Add(0x78); data.Add(0x9C); }
                int offset = 0;
                while (offset < tileData.Length)
                {
                    int count = Math.Min(maxBlock, tileData.Length - offset);
                    data.Add(0); // BFINAL=0, BTYPE=00 (stored)
                    data.Add((byte)count);
                    data.Add((byte)(count >> 8));
                    data.Add((byte)~count);
                    data.Add((byte)((~count) >> 8));
                    for (int i = 0; i < count; i++) data.Add(tileData[offset + i]);
                    offset += count;
                }
                // Empty stored block = Z_SYNC_FLUSH boundary at the end of the rectangle.
                data.Add(0); data.Add(0); data.Add(0); data.Add(0xFF); data.Add(0xFF);
                return data.ToArray();
            }

            private static byte[] BuildIncrementalUpdate(byte[] oldPixels, byte[] newPixels, int width, int height, int blockSize)
            {
                List<byte[]> rects = new List<byte[]>();
                for (int by = 0; by < height; by += blockSize)
                {
                    int bh = Math.Min(blockSize, height - by);
                    for (int bx = 0; bx < width; bx += blockSize)
                    {
                        int bw = Math.Min(blockSize, width - bx);
                        bool changed = false;
                        for (int row = 0; row < bh && !changed; row++)
                        {
                            int offset = ((by + row) * width + bx) * 4;
                            int bytes = bw * 4;
                            for (int i = 0; i < bytes; i++)
                            {
                                if (oldPixels[offset + i] != newPixels[offset + i]) { changed = true; break; }
                            }
                        }
                        if (!changed) continue;

                        List<byte> rect = new List<byte>(20 + bw * bh * 4);
                        AddU16(rect, bx); AddU16(rect, by); AddU16(rect, bw); AddU16(rect, bh); AddS32(rect, 0); // Raw
                        for (int row = 0; row < bh; row++)
                        {
                            int offset = ((by + row) * width + bx) * 4;
                            for (int i = 0; i < bw * 4; i++) rect.Add(newPixels[offset + i]);
                        }
                        rects.Add(rect.ToArray());
                    }
                }
                if (rects.Count == 0) return null;
                List<byte> data = new List<byte>();
                data.Add(0); data.Add(0); AddU16(data, rects.Count);
                for (int i = 0; i < rects.Count; i++) data.AddRange(rects[i]);
                return data.ToArray();
            }

            private static byte[] BuildServerCutText(string text)
            {
                if (text == null) return null;
                byte[] data = Encoding.GetEncoding(28591).GetBytes(text);
                List<byte> message = new List<byte>(8 + data.Length);
                message.Add(3); // ServerCutText
                message.Add(0); message.Add(0); message.Add(0); // padding
                AddU32(message, (uint)data.Length);
                message.AddRange(data);
                return message.ToArray();
            }

            private static byte[] BuildCursorMessage()
            {
                string[] shape = new string[]
                {
                    "#...............",
                    "##..............",
                    "#W#.............",
                    "#WW#............",
                    "#WWW#...........",
                    "#WWWW#..........",
                    "#WWWWW#.........",
                    "#WWWWWW#........",
                    "#WWWWWWW#.......",
                    "#WWWWWWWW#......",
                    "#WWWWW#####.....",
                    "#WW#WW#.........",
                    "#W#.#WW#........",
                    "##..#WW#........",
                    "#....#WW#.......",
                    ".....#WW#......."
                };
                int w = 16, h = 16;
                byte[] pixels = new byte[w * h * 4];
                byte[] mask = new byte[2 * h];
                for (int y = 0; y < h; y++)
                {
                    for (int x = 0; x < w; x++)
                    {
                        char c = shape[y][x];
                        if (c == '.') continue;
                        int o = (y * w + x) * 4;
                        byte value = c == 'W' ? (byte)255 : (byte)20;
                        pixels[o] = value; pixels[o + 1] = value; pixels[o + 2] = value; pixels[o + 3] = 0;
                        mask[y * 2 + (x >> 3)] |= (byte)(0x80 >> (x & 7));
                    }
                }
                List<byte> data = new List<byte>();
                data.Add(0); data.Add(0); AddU16(data, 1);
                AddU16(data, 0); AddU16(data, 0); AddU16(data, w); AddU16(data, h); AddS32(data, -239); // hotspot (0,0)
                data.AddRange(pixels);
                data.AddRange(mask);
                return data.ToArray();
            }

            private static byte[] Concat(byte[] a, byte[] b)
            {
                byte[] result = new byte[a.Length + b.Length];
                Buffer.BlockCopy(a, 0, result, 0, a.Length);
                Buffer.BlockCopy(b, 0, result, a.Length, b.Length);
                return result;
            }

            private static void AddU16(List<byte> buffer, int value)
            {
                buffer.Add((byte)(value >> 8)); buffer.Add((byte)value);
            }

            private static void AddU32(List<byte> buffer, uint value)
            {
                buffer.Add((byte)(value >> 24)); buffer.Add((byte)(value >> 16));
                buffer.Add((byte)(value >> 8)); buffer.Add((byte)value);
            }

            private static void AddS32(List<byte> buffer, int value)
            {
                AddU32(buffer, unchecked((uint)value));
            }
        }

        // ------------------------------------------------------------------
        // Synthetic desktop rendering
        // ------------------------------------------------------------------

        private sealed class DemoRenderer : IDisposable
        {
            private readonly int width;
            private readonly int height;
            private readonly bool tls;
            private readonly bool plainAuth;
            private readonly Font fontTop;
            private readonly Font fontTitle;
            private readonly Font fontClock;
            private readonly Font fontHeading;
            private readonly Font fontBody;
            private readonly Font fontBullet;
            private readonly Font fontCardSmall;
            private readonly Font fontCardTitle;
            private readonly Font fontCardRow;
            private readonly Font fontStatus;

            public DemoRenderer(int width, int height, bool tls, bool plainAuth)
            {
                this.width = width;
                this.height = height;
                this.tls = tls;
                this.plainAuth = plainAuth;
                fontTop = new Font("Segoe UI", 9f);
                fontTitle = new Font("Segoe UI", 11f, FontStyle.Bold);
                fontClock = new Font("Consolas", 10f, FontStyle.Bold);
                fontHeading = new Font("Segoe UI", 17f, FontStyle.Bold);
                fontBody = new Font("Segoe UI", 10f);
                fontBullet = new Font("Segoe UI", 10f);
                fontCardSmall = new Font("Segoe UI", 8f, FontStyle.Bold);
                fontCardTitle = new Font("Segoe UI", 16f, FontStyle.Bold);
                fontCardRow = new Font("Segoe UI", 9.5f);
                fontStatus = new Font("Segoe UI", 9f);
            }

            public void Dispose()
            {
                fontTop.Dispose(); fontTitle.Dispose(); fontClock.Dispose(); fontHeading.Dispose();
                fontBody.Dispose(); fontBullet.Dispose(); fontCardSmall.Dispose(); fontCardTitle.Dispose();
                fontCardRow.Dispose(); fontStatus.Dispose();
            }

            public byte[] Render(DateTime now, int phase)
            {
                using (Bitmap bmp = new Bitmap(width, height, PixelFormat.Format32bppRgb))
                using (Graphics g = Graphics.FromImage(bmp))
                {
                    g.SmoothingMode = SmoothingMode.AntiAlias;
                    g.PixelOffsetMode = PixelOffsetMode.HighQuality;
                    g.TextRenderingHint = TextRenderingHint.ClearTypeGridFit;

                    using (LinearGradientBrush background = new LinearGradientBrush(new Rectangle(0, 0, width, height),
                        Color.FromArgb(11, 25, 39), Color.FromArgb(23, 74, 108), 35f))
                    {
                        g.FillRectangle(background, 0, 0, width, height);
                    }
                    using (Pen ring = new Pen(Color.FromArgb(26, 125, 205, 255), Math.Max(2f, width / 500f)))
                    {
                        g.DrawEllipse(ring, width - 250, -150, 390, 390);
                        g.DrawEllipse(ring, width - 170, -70, 230, 230);
                        g.DrawEllipse(ring, -150, height - 190, 330, 330);
                    }

                    // Top desktop bar.
                    using (SolidBrush bar = new SolidBrush(Color.FromArgb(150, 7, 17, 27)))
                    {
                        g.FillRectangle(bar, 0, 0, width, 30);
                    }
                    using (SolidBrush white = new SolidBrush(Color.FromArgb(220, 232, 244)))
                    {
                        g.DrawString("GoVNC demo server", fontTop, white, 12f, 7f);
                        string desktopClock = now.ToString("HH:mm:ss", CultureInfo.InvariantCulture);
                        SizeF clockSize = g.MeasureString(desktopClock, fontTop);
                        g.DrawString(desktopClock, fontTop, white, width - 12f - clockSize.Width, 7f);
                    }

                    // Window geometry.
                    int ww = Math.Min(width - 56, 820);
                    int wh = Math.Min(height - 88, 486);
                    if (ww < 320) ww = width - 24;
                    if (wh < 240) wh = height - 48;
                    int wx = (width - ww) / 2;
                    int wy = (height - wh) / 2 + 10;

                    using (GraphicsPath shadow = RoundedRect(wx + 7, wy + 9, ww, wh, 14))
                    using (SolidBrush shadowBrush = new SolidBrush(Color.FromArgb(70, 0, 0, 0)))
                    {
                        g.FillPath(shadowBrush, shadow);
                    }
                    using (GraphicsPath body = RoundedRect(wx, wy, ww, wh, 14))
                    using (SolidBrush bodyBrush = new SolidBrush(Color.FromArgb(246, 248, 252)))
                    {
                        g.FillPath(bodyBrush, body);
                    }

                    // Title bar.
                    Color titleColor = Color.FromArgb(25, 41, 66);
                    using (GraphicsPath title = RoundedRect(wx, wy, ww, 46, 14))
                    using (SolidBrush titleBrush = new SolidBrush(titleColor))
                    {
                        g.FillPath(titleBrush, title);
                        g.FillRectangle(titleBrush, wx, wy + 24, ww, 22);
                    }
                    using (SolidBrush red = new SolidBrush(Color.FromArgb(255, 95, 86)))
                    using (SolidBrush yellow = new SolidBrush(Color.FromArgb(255, 189, 46)))
                    using (SolidBrush green = new SolidBrush(Color.FromArgb(39, 201, 63)))
                    {
                        g.FillEllipse(red, wx + 18, wy + 17, 12, 12);
                        g.FillEllipse(yellow, wx + 36, wy + 17, 12, 12);
                        g.FillEllipse(green, wx + 54, wy + 17, 12, 12);
                    }
                    using (SolidBrush white = new SolidBrush(Color.FromArgb(240, 244, 250)))
                    {
                        g.DrawString("GoVNC Demo Desktop", fontTitle, white, wx + 84, wy + 13);
                        string clock = now.ToString("HH:mm:ss", CultureInfo.InvariantCulture);
                        SizeF clockSize = g.MeasureString(clock, fontClock);
                        g.DrawString(clock, fontClock, white, wx + ww - 16 - clockSize.Width, wy + 12);
                    }

                    int contentTop = wy + 66;
                    bool showCard = ww >= 620;
                    int textWidth = showCard ? ww - 286 : ww - 68;

                    using (SolidBrush heading = new SolidBrush(Color.FromArgb(20, 34, 54)))
                    using (SolidBrush bodyText = new SolidBrush(Color.FromArgb(74, 88, 106)))
                    {
                        g.DrawString("Remote desktop is working.", fontHeading, heading, wx + 34, contentTop - 4);
                        string paragraph = "This is a live RFB framebuffer from the mock VNC server. Mouse and keyboard input are sent back over the protocol and logged in the server console.";
                        RectangleF paragraphRect = new RectangleF(wx + 34, contentTop + 38, textWidth, 58);
                        g.DrawString(paragraph, fontBody, bodyText, paragraphRect);
                    }

                    string[] bullets = new string[]
                    {
                        "Single portable EXE, no installer, no admin rights",
                        "ZRLE, Hextile, Raw, CopyRect and RRE encodings",
                        "VeNCrypt TLS with certificate verification",
                        "Keyboard, mouse, wheel, clipboard and cursor updates"
                    };
                    int bulletTop = contentTop + 102;
                    for (int i = 0; i < bullets.Length; i++)
                    {
                        int y = bulletTop + i * 34;
                        if (y + 26 > wy + wh - 56) break;

                        using (SolidBrush circle = new SolidBrush(Color.FromArgb(224, 240, 232)))
                        using (Pen check = new Pen(Color.FromArgb(22, 140, 88), 2.2f))
                        using (SolidBrush text = new SolidBrush(Color.FromArgb(48, 62, 80)))
                        {
                            g.FillEllipse(circle, wx + 34, y + 1, 22, 22);
                            g.DrawLines(check, new PointF[]
                            {
                                new PointF(wx + 39, y + 12), new PointF(wx + 43.5f, y + 16.5f), new PointF(wx + 51, y + 7.5f)
                            });
                            g.DrawString(bullets[i], fontBullet, text, wx + 66, y);
                        }
                    }

                    if (showCard)
                    {
                        int cardW = 202;
                        int cardH = 204;
                        int cardX = wx + ww - cardW - 30;
                        int cardY = contentTop + 12;
                        using (GraphicsPath cardPath = RoundedRect(cardX, cardY, cardW, cardH, 12))
                        using (LinearGradientBrush cardBrush = new LinearGradientBrush(new Rectangle(cardX, cardY, cardW, cardH),
                            Color.FromArgb(22, 126, 194), Color.FromArgb(10, 72, 118), 90f))
                        {
                            g.FillPath(cardBrush, cardPath);
                        }
                        using (SolidBrush pale = new SolidBrush(Color.FromArgb(190, 228, 245, 255)))
                        using (SolidBrush bright = new SolidBrush(Color.White))
                        {
                            g.DrawString("SESSION", fontCardSmall, pale, cardX + 18, cardY + 16);
                            g.DrawString("Mock VNC", fontCardTitle, bright, cardX + 18, cardY + 30);
                            string securityLabel = tls ? (plainAuth ? "TLS + username" : "TLS + VNC") : "Classic VNC";
                            string[] rows = new string[]
                            {
                                "Protocol    RFB 3.8",
                                "Encoding    ZRLE",
                                "Framebuffer  " + width + " x " + height,
                                "Security    " + securityLabel
                            };
                            for (int i = 0; i < rows.Length; i++)
                            {
                                g.DrawString(rows[i], fontCardRow, bright, cardX + 18, cardY + 80 + i * 25);
                            }
                        }
                        using (SolidBrush dot = new SolidBrush(Color.FromArgb(126, 235, 170)))
                        {
                            g.FillEllipse(dot, cardX + 18, cardY + cardH - 28, 8, 8);
                        }
                        using (SolidBrush bright = new SolidBrush(Color.White))
                        {
                            g.DrawString("Connected", fontStatus, bright, cardX + 32, cardY + cardH - 35);
                        }
                    }

                    // Bottom status strip inside the window: label + animated track.
                    int statusY = wy + wh - 42;
                    using (Pen divider = new Pen(Color.FromArgb(224, 229, 236)))
                    {
                        g.DrawLine(divider, wx + 34, statusY - 10, wx + ww - 34, statusY - 10);
                    }
                    using (SolidBrush statusDot = new SolidBrush(Color.FromArgb(40, 180, 110)))
                    using (SolidBrush text = new SolidBrush(Color.FromArgb(55, 70, 88)))
                    {
                        g.FillEllipse(statusDot, wx + 34, statusY + 4, 10, 10);
                        g.DrawString("Live session", fontStatus, text, wx + 50, statusY);
                    }
                    int trackX = wx + 140;
                    int trackW = Math.Min(220, Math.Max(60, ww - 200));
                    int trackY = statusY + 11;
                    using (SolidBrush track = new SolidBrush(Color.FromArgb(216, 223, 232)))
                    {
                        g.FillRectangle(track, trackX, trackY - 2, trackW, 4);
                    }
                    int period = 46;
                    int step = phase % (period * 2);
                    if (step > period) step = period * 2 - step;
                    float dotX = trackX + (trackW - 12) * step / (float)period;
                    using (SolidBrush moving = new SolidBrush(Color.FromArgb(14, 118, 188)))
                    {
                        g.FillEllipse(moving, dotX, trackY - 6, 12, 12);
                    }
                    using (SolidBrush text = new SolidBrush(Color.FromArgb(110, 124, 142)))
                    {
                        string hint = "phase " + phase.ToString(CultureInfo.InvariantCulture);
                        SizeF hintSize = g.MeasureString(hint, fontStatus);
                        g.DrawString(hint, fontStatus, text, wx + ww - 34 - hintSize.Width, statusY);
                    }

                    BitmapData data = bmp.LockBits(new Rectangle(0, 0, width, height), ImageLockMode.ReadOnly, PixelFormat.Format32bppRgb);
                    try
                    {
                        byte[] pixels = new byte[width * height * 4];
                        for (int row = 0; row < height; row++)
                        {
                            Marshal.Copy(IntPtr.Add(data.Scan0, row * data.Stride), pixels, row * width * 4, width * 4);
                        }
                        return pixels;
                    }
                    finally
                    {
                        bmp.UnlockBits(data);
                    }
                }
            }

            private static GraphicsPath RoundedRect(float x, float y, float w, float h, float radius)
            {
                GraphicsPath path = new GraphicsPath();
                float d = radius * 2f;
                path.AddArc(x, y, d, d, 180, 90);
                path.AddArc(x + w - d, y, d, d, 270, 90);
                path.AddArc(x + w - d, y + h - d, d, d, 0, 90);
                path.AddArc(x, y + h - d, d, d, 90, 90);
                path.CloseFigure();
                return path;
            }
        }

        private static bool VerifyVncResponse(string password, byte[] challenge, byte[] response)
        {
            byte[] passwordBytes = Encoding.GetEncoding(28591).GetBytes(password ?? "");
            byte[] plainKey = new byte[8];
            Buffer.BlockCopy(passwordBytes, 0, plainKey, 0, Math.Min(8, passwordBytes.Length));
            byte[] key = new byte[8];
            for (int i = 0; i < 8; i++)
            {
                int x = plainKey[i];
                int result = 0;
                for (int bit = 0; bit < 8; bit++) { result = (result << 1) | (x & 1); x >>= 1; }
                key[i] = (byte)result;
            }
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
    }
}
