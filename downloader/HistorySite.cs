using System.Net;
using System.Security.Cryptography;
using System.Text.Json;
using System.Text.RegularExpressions;
using Google.Protobuf.WellKnownTypes;
using TfParser.Downloader.Protocol;

namespace TfParser.Downloader;

/// <summary>
/// Reads the match history tabs of Steam's "Personal Game Data" page, as a browser does with
/// "Load more history". The page isn't an API and shows only the logged-in account's own data; the
/// daemon reads the matches out of the HTML.
/// </summary>
sealed partial class HistorySite : IDisposable
{
    static readonly Uri Community = new("https://steamcommunity.com");
    // Between requests, so Steam isn't hammered: no limit was seen at this pace (2026-12-22).
    static readonly TimeSpan Pace = TimeSpan.FromSeconds(1.5);

    readonly HttpClient http;
    readonly ulong steamId;
    readonly string session = Convert.ToHexString(RandomNumberGenerator.GetBytes(12)).ToLowerInvariant();

    public HistorySite(ulong steamId, string accessToken)
    {
        this.steamId = steamId;
        var cookies = new CookieContainer();
        cookies.Add(Community, new Cookie("steamLoginSecure", Uri.EscapeDataString($"{steamId}||{accessToken}")) { Secure = true, HttpOnly = true });
        cookies.Add(Community, new Cookie("sessionid", session) { Secure = true });
        cookies.Add(Community, new Cookie("Steam_Language", "english"));
        http = new HttpClient(new HttpClientHandler { CookieContainer = cookies, AutomaticDecompression = DecompressionMethods.All })
        {
            Timeout = TimeSpan.FromSeconds(60),
        };
        http.DefaultRequestHeaders.UserAgent.ParseAdd("Mozilla/5.0");
    }

    /// <summary>Sends the tab's matches, newest first, until tab.Since or the oldest Steam has.</summary>
    public async Task ReadAsync(HistoryTab tab, Action<HistoryPage> send)
    {
        var (page, at) = await GetAsync($"{Community}profiles/{steamId}/gcpd/730?tab={tab.Name}");
        if (!page.Contains("personaldata_elements_container"))
        {
            throw new SteamFailure(Failure.Types.Kind.Other, "Steam didn't show the match history page");
        }
        var more = ContinueToken().Match(page).Groups[1].Value;
        if (tab.From is not null)
        {
            page = "";
            more = ((ulong)tab.From.Seconds << 31).ToString();
        }
        var seen = new HashSet<string>();
        while (true)
        {
            // Without a new token there's nothing older.
            var last = !ulong.TryParse(more, out var token) || token == 0 || !seen.Add(more);
            var part = new HistoryPage { Tab = tab.Name, Html = page };
            if (!last)
            {
                // The token is like a match ID: its upper bits are the time it continues from.
                part.Reached = new Timestamp { Seconds = (long)(token >> 31) };
                last = tab.Since is not null && part.Reached.Seconds < tab.Since.Seconds;
            }
            part.TabDone = last;
            send(part);
            if (last)
            {
                return;
            }
            await Task.Delay(Pace);
            var (body, _) = await GetAsync($"{Community.GetLeftPart(UriPartial.Authority)}{at.AbsolutePath}?ajax=1&tab={tab.Name}&continue_token={more}&sessionid={session}");
            try
            {
                using var json = JsonDocument.Parse(body);
                var root = json.RootElement;
                if (!root.TryGetProperty("success", out var ok) || ok.ToString() is "False" or "0")
                {
                    throw new SteamFailure(Failure.Types.Kind.Other, "Steam stopped sending the match history");
                }
                page = root.TryGetProperty("html", out var h) ? h.ToString() : "";
                more = root.TryGetProperty("continue_token", out var t) ? t.ToString() : "";
            }
            catch (JsonException)
            {
                throw new SteamFailure(Failure.Types.Kind.Other, "Steam sent an unexpected answer for the match history");
            }
        }
    }

    async Task<(string Body, Uri At)> GetAsync(string url)
    {
        var why = "";
        foreach (var wait in new[] { 0, 10, 30, 90, 180 })
        {
            await Task.Delay(TimeSpan.FromSeconds(wait));
            try
            {
                using var res = await http.GetAsync(url);
                if (res.IsSuccessStatusCode)
                {
                    return (await res.Content.ReadAsStringAsync(), res.RequestMessage!.RequestUri!);
                }
                why = $"HTTP {(int)res.StatusCode}";
            }
            catch (Exception e) when (e is HttpRequestException or TaskCanceledException or IOException)
            {
                why = e.GetType().Name;
            }
            Console.Error.WriteLine($"match history: {why}"); // never the URL: it has the session ID
        }
        throw new SteamFailure(Failure.Types.Kind.SteamUnreachable, $"Steam's website doesn't answer ({why})");
    }

    [GeneratedRegex(@"g_sGcContinueToken = '(\d+)'")]
    private static partial Regex ContinueToken();

    public void Dispose() => http.Dispose();
}
