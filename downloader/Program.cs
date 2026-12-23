using Google.Protobuf;
using Google.Protobuf.WellKnownTypes;
using SteamKit2;
using SteamKit2.GC.CSGO.Internal;
using TfParser.Downloader;
using TfParser.Downloader.Protocol;

// The downloader: a short-lived child process of the daemon, like the parser worker. It
// reads one Command from standard input and writes Events to standard output, then exits. Logs go
// to standard error. Secrets come and go only through the pipes.
//
//   tfparser-downloader             run one command from the daemon
//   tfparser-downloader selftest    check share code decoding and match info encoding offline

if (args is ["selftest"])
{
    return SelfTest();
}
if (args.Length != 0)
{
    Console.Error.WriteLine("usage: tfparser-downloader [selftest]");
    return 2;
}

var output = Console.OpenStandardOutput();
var command = Command.Parser.ParseDelimitedFrom(Console.OpenStandardInput());
var clientVersion = command.ClientVersion != 0 ? command.ClientVersion : SteamSession.DefaultClientVersion;

try
{
    using var session = new SteamSession(clientVersion);
    await session.ConnectAsync(TimeSpan.FromSeconds(30));
    switch (command.CommandCase)
    {
        case Command.CommandOneofCase.Login:
            await Login(session);
            break;
        case Command.CommandOneofCase.Fetch:
            await Fetch(session, command.Fetch);
            break;
        case Command.CommandOneofCase.History:
            await History(session, command.History);
            break;
        default:
            Fail(Failure.Types.Kind.Other, "no command");
            return 2;
    }
}
catch (SteamFailure e)
{
    Fail(e.Kind, e.Message);
}
catch (Exception e)
{
    Console.Error.WriteLine(e);
    Fail(Failure.Types.Kind.Other, e.Message);
}
return 0;

async Task Login(SteamSession session)
{
    var result = await session.LogInWithQrAsync(url => Send(new Event { QrChallenge = new QrChallenge { Url = url } }));
    Send(new Event { LoggedIn = new LoggedIn { AccountName = result.AccountName, SteamId = result.SteamId, RefreshToken = result.RefreshToken } });
}

async Task Fetch(SteamSession session, Fetch fetch)
{
    var steamId = await session.LogOnAsync(fetch.AccountName, fetch.RefreshToken);
    Send(new Event { LoggedIn = new LoggedIn { AccountName = fetch.AccountName, SteamId = steamId } });

    // Before appearing as "playing CS2": if the account plays in another session, joining the Game
    // Coordinator would get one of the sessions disconnected. Wait for CS2 to close instead.
    if (await session.PlayingElsewhereAsync(TimeSpan.FromSeconds(3)))
    {
        throw new SteamFailure(Failure.Types.Kind.PlayingElsewhere, "the account is playing in another session");
    }
    foreach (var raw in fetch.ShareCodes)
    {
        var code = ShareCode.Decode(raw);
        var list = await session.RequestMatchInfoAsync(code, TimeSpan.FromSeconds(60));
        var match = list.matches.FirstOrDefault();
        var info = new MatchInfo { ShareCode = raw, MatchId = code.MatchId };
        if (match is null)
        {
            info.NotFound = true;
        }
        else
        {
            info.PlayedAt = Timestamp.FromDateTimeOffset(DateTimeOffset.FromUnixTimeSeconds(match.matchtime));
            // The last round's stats hold the demo URL in their 'map' field; empty once expired.
            info.DemoUrl = match.roundstatsall.LastOrDefault()?.map ?? "";
            using var buf = new MemoryStream();
            GcProtobufModel.Instance.Serialize(buf, match);
            info.Info = ByteString.CopyFrom(buf.ToArray());
        }
        Send(new Event { Match = info });
    }
}

async Task History(SteamSession session, History history)
{
    var steamId = await session.LogOnAsync(history.AccountName, history.RefreshToken);
    Send(new Event { LoggedIn = new LoggedIn { AccountName = history.AccountName, SteamId = steamId } });
    var token = await session.WebTokenAsync(history.RefreshToken);
    session.Disconnect(); // the website needs no Steam connection
    using var site = new HistorySite(steamId, token);
    foreach (var tab in history.Tabs)
    {
        await site.ReadAsync(tab, page => Send(new Event { HistoryPage = page }));
    }
}

void Send(Event e)
{
    lock (output)
    {
        e.WriteDelimitedTo(output);
        output.Flush();
    }
}

void Fail(Failure.Types.Kind kind, string message) =>
    Send(new Event { Failure = new Failure { Kind = kind, Message = message } });

static int SelfTest()
{
    // Known example from the community's share code documentation.
    const string code = "CSGO-GADqf-jjyJ8-cSP2r-smZRo-TO2xK";
    var expected = new ShareCode(3230642215713767580, 3230647599455273103, 55788);

    var decoded = ShareCode.Decode(code);
    var reencoded = decoded.Encode();
    Console.WriteLine($"decoded:    {decoded}");
    Console.WriteLine($"re-encoded: {reencoded}");

    // The .dem.info file is the match serialized by the source-generated model (native AOT):
    // matchid is field 1, matchtime field 2, which the daemon reads for the date.
    using var info = new MemoryStream();
    GcProtobufModel.Instance.Serialize(info, new CDataGCCStrike15_v2_MatchInfo { matchid = 42, matchtime = 1700000000 });
    var infoOk = info.ToArray().SequenceEqual(new byte[] { 0x08, 0x2a, 0x10, 0x80, 0xe2, 0xcf, 0xaa, 0x06 });
    Console.WriteLine($"match info: {Convert.ToHexString(info.ToArray())}");

    var ok = decoded == expected && reencoded == code && infoOk;
    Console.WriteLine(ok ? "OK" : $"FAILED, expected {expected}");
    return ok ? 0 : 1;
}
