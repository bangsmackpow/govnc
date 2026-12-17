using System;
using System.Threading;
using System.Windows.Forms;

namespace GoVnc
{
    internal static class Program
    {
        internal static string VersionString
        {
            get
            {
                Version version = typeof(Program).Assembly.GetName().Version;
                return version != null ? version.ToString() : "1.1.0.0";
            }
        }

        /// <summary>
        /// Writes to a redirected stdout, or attaches to the parent console when
        /// launched from cmd/PowerShell. Returns false when no console is available
        /// (for example when started from Explorer), so callers can show a dialog.
        /// </summary>
        private static bool TryWriteToConsole(string text)
        {
            try
            {
                if (!Console.IsOutputRedirected)
                {
                    if (!NativeMethods.AttachConsole(NativeMethods.ATTACH_PARENT_PROCESS)) return false;
                }
                Console.WriteLine(text);
                Console.Out.Flush();
                return true;
            }
            catch (Exception)
            {
                return false;
            }
        }

        [STAThread]
        private static int Main(string[] args)
        {
            CliOptions options = CliOptions.Parse(args);

            if (options.ShowVersion)
            {
                string text = "GoVNC " + VersionString;
                if (!TryWriteToConsole(text))
                {
                    MessageBox.Show(text, "GoVNC", MessageBoxButtons.OK, MessageBoxIcon.Information);
                }
                return 0;
            }

            if (options.ShowHelp)
            {
                if (!TryWriteToConsole(CliOptions.Usage))
                {
                    MessageBox.Show(CliOptions.Usage, "GoVNC", MessageBoxButtons.OK, MessageBoxIcon.Information);
                }
                return 0;
            }

            if (options.ParseError != null)
            {
                string text = options.ParseError + "\r\n\r\n" + CliOptions.Usage;
                if (!TryWriteToConsole(text))
                {
                    MessageBox.Show(text, "GoVNC", MessageBoxButtons.OK, MessageBoxIcon.Warning);
                }
                return 2;
            }

            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            Application.SetUnhandledExceptionMode(UnhandledExceptionMode.CatchException);
            Application.ThreadException += delegate(object sender, ThreadExceptionEventArgs e)
            {
                MessageBox.Show("Unexpected error:\r\n" + e.Exception.Message, "GoVNC", MessageBoxButtons.OK, MessageBoxIcon.Error);
            };

            using (MainForm form = new MainForm(options))
            {
                Application.Run(form);
            }
            return 0;
        }
    }
}
