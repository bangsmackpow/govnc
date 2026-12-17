using System;
using System.Drawing;
using System.Runtime.InteropServices;
using System.Windows.Forms;
using GoVnc;

namespace GoVnc.Tests
{
    internal static class CursorBuilderTests
    {
        [StructLayout(LayoutKind.Sequential)]
        private struct ICONINFO
        {
            public bool fIcon;
            public int xHotspot;
            public int yHotspot;
            public IntPtr hbmMask;
            public IntPtr hbmColor;
        }

        [StructLayout(LayoutKind.Sequential)]
        private struct BITMAP
        {
            public int bmType;
            public int bmWidth;
            public int bmHeight;
            public int bmWidthBytes;
            public ushort bmPlanes;
            public ushort bmBitsPixel;
            public IntPtr bmBits;
        }

        [DllImport("user32.dll")]
        private static extern bool GetIconInfo(IntPtr hIcon, out ICONINFO info);

        [DllImport("gdi32.dll")]
        private static extern bool DeleteObject(IntPtr hObject);

        [DllImport("gdi32.dll")]
        private static extern int GetObject(IntPtr hObject, int size, out BITMAP bitmap);

        private sealed class CursorInfo
        {
            public int Width;
            public int Height;
            public int HotspotX;
            public int HotspotY;
            public string Describe() { return Width + "x" + Height + " hotspot " + HotspotX + "," + HotspotY; }
        }

        private static CursorInfo Inspect(Cursor cursor)
        {
            ICONINFO info;
            if (!GetIconInfo(cursor.Handle, out info)) throw new Exception("GetIconInfo failed");
            try
            {
                CursorInfo result = new CursorInfo();
                result.HotspotX = info.xHotspot;
                result.HotspotY = info.yHotspot;
                if (info.hbmColor != IntPtr.Zero)
                {
                    BITMAP bmp;
                    if (GetObject(info.hbmColor, Marshal.SizeOf(typeof(BITMAP)), out bmp) == 0) throw new Exception("GetObject(hbmColor) failed");
                    result.Width = bmp.bmWidth;
                    result.Height = bmp.bmHeight;
                }
                else if (info.hbmMask != IntPtr.Zero)
                {
                    BITMAP bmp;
                    if (GetObject(info.hbmMask, Marshal.SizeOf(typeof(BITMAP)), out bmp) == 0) throw new Exception("GetObject(hbmMask) failed");
                    result.Width = bmp.bmWidth;
                    result.Height = bmp.bmHeight / 2;
                }
                return result;
            }
            finally
            {
                if (info.hbmMask != IntPtr.Zero) DeleteObject(info.hbmMask);
                if (info.hbmColor != IntPtr.Zero) DeleteObject(info.hbmColor);
            }
        }

        private static void Check(int width, int height, int hotX, int hotY)
        {
            byte[] bgra = new byte[width * height * 4];
            for (int y = 0; y < height; y++)
            {
                for (int x = 0; x < width; x++)
                {
                    int o = (y * width + x) * 4;
                    bool opaque = ((x + y) & 1) == 0;
                    bgra[o] = 0x30; bgra[o + 1] = 0x80; bgra[o + 2] = 0xD0; bgra[o + 3] = (byte)(opaque ? 255 : 0);
                }
            }
            CursorImage image = new CursorImage();
            image.Width = width; image.Height = height; image.HotspotX = hotX; image.HotspotY = hotY; image.Bgra = bgra;
            using (Cursor cursor = CursorBuilder.Create(image))
            {
                CursorInfo info = Inspect(cursor);
                if (info.Width != width || info.Height != height || info.HotspotX != hotX || info.HotspotY != hotY)
                {
                    throw new Exception("expected " + width + "x" + height + " hotspot " + hotX + "," + hotY + ", got " + info.Describe());
                }
            }
        }

        private static int Main()
        {
            try
            {
                Check(16, 16, 5, 7);
                Check(32, 32, 31, 31);
                Check(3, 2, 2, 1);

                // An empty RFB cursor produces a 1x1 fully transparent cursor (hides the local pointer).
                CursorImage empty = new CursorImage();
                empty.Width = 0; empty.Height = 0; empty.HotspotX = 0; empty.HotspotY = 0; empty.Bgra = null;
                using (Cursor cursor = CursorBuilder.Create(empty))
                {
                    CursorInfo info = Inspect(cursor);
                    if (info.Width != 1 || info.Height != 1 || info.HotspotX != 0 || info.HotspotY != 0)
                    {
                        throw new Exception("empty cursor expected 1x1 hotspot 0,0, got " + info.Describe());
                    }
                }

                Console.WriteLine("PASS  CursorBuilder (size, hotspot and hidden cursor)");
                return 0;
            }
            catch (Exception ex)
            {
                Console.WriteLine("FAIL  CursorBuilder: " + ex.Message);
                return 1;
            }
        }
    }
}
