using SteamKit2;
using SteamKit2.Authentication;
using SteamKit2.GC;
using SteamKit2.GC.CSGO.Internal;
using SteamKit2.Internal;
using TfParser.Downloader.Protocol;

namespace TfParser.Downloader;

/// <summary>A failure to report to the daemon, with its kind.</summary>
sealed class SteamFailure(Failure.Types.Kind kind, string message) : Exception(message)
{
    public Failure.Types.Kind Kind { get; } = kind;
}

/// <summary>The account a QR login logged into, and its refresh token for later logins.</summary>
sealed record QrLogin(string AccountName, ulong SteamId, string RefreshToken);

/// <summary>
/// A connection to Steam that can log in (QR code or refresh token) and talk to the CS2 Game Coordinator.
/// SteamKit delivers results through callbacks; this class turns them into awaitable tasks.
/// </summary>
sealed class SteamSession : IDisposable
{
    const uint Cs2AppId = 730;
    // CS2 client version reported to the GC when the daemon doesn't know the installed one
    // (game/csgo/steam.inf). Taken from node-globaloffensive; still accepted in 2026.
    public const uint DefaultClientVersion = 2000244;
    readonly uint clientVersion;

    readonly SteamClient client = new();
    readonly CallbackManager manager;
    readonly SteamUser user;
    readonly SteamGameCoordinator gameCoordinator;
    readonly CancellationTokenSource stop = new();
    readonly Task callbackLoop;

    TaskCompletionSource connected = NewTcs();
    TaskCompletionSource loggedOn = NewTcs();
    TaskCompletionSource gcWelcome = NewTcs();
    TaskCompletionSource<CMsgGCCStrike15_v2_MatchList> matchList = NewTcs<CMsgGCCStrike15_v2_MatchList>();
    readonly TaskCompletionSource<bool> playingState = new(TaskCreationOptions.RunContinuationsAsynchronously);
    bool helloDone;
    // Set once we appear as "playing CS2": a disconnect after that is Steam ending one of two game
    // sessions on the account, as the prototype saw with CS2 open.
    volatile bool announced;

    public SteamSession(uint clientVersion)
    {
        this.clientVersion = clientVersion;
        manager = new CallbackManager(client);
        user = client.GetHandler<SteamUser>()!;
        gameCoordinator = client.GetHandler<SteamGameCoordinator>()!;

        manager.Subscribe<SteamClient.ConnectedCallback>(_ => connected.TrySetResult());
        manager.Subscribe<SteamClient.DisconnectedCallback>(OnDisconnected);
        manager.Subscribe<SteamUser.LoggedOnCallback>(OnLoggedOn);
        manager.Subscribe<SteamGameCoordinator.MessageCallback>(OnGcMessage);
        manager.Subscribe<SteamUser.PlayingSessionStateCallback>(c => playingState.TrySetResult(c.PlayingBlocked));

        callbackLoop = Task.Run(() =>
        {
            while (!stop.IsCancellationRequested)
            {
                manager.RunWaitCallbacks(TimeSpan.FromMilliseconds(200));
            }
        });
    }

    public async Task ConnectAsync(TimeSpan timeout)
    {
        client.Connect();
        try
        {
            await connected.Task.WaitAsync(timeout);
        }
        catch (Exception e) when (e is TimeoutException or InvalidOperationException)
        {
            throw new SteamFailure(Failure.Types.Kind.SteamUnreachable, "couldn't connect to Steam");
        }
    }

    /// <summary>
    /// Logs in with a QR code scanned in the Steam mobile app. challenge receives the URL to show as
    /// a QR code, again whenever Steam refreshes it.
    /// </summary>
    public async Task<QrLogin> LogInWithQrAsync(Action<string> challenge)
    {
        var authSession = await client.Authentication.BeginAuthSessionViaQRAsync(new AuthSessionDetails
        {
            DeviceFriendlyName = "TopFrag Stats",
        });
        authSession.ChallengeURLChanged = () => challenge(authSession.ChallengeURL);
        challenge(authSession.ChallengeURL);

        var result = await authSession.PollingWaitForResultAsync();
        var steamId = await LogOnAsync(result.AccountName, result.RefreshToken);
        return new QrLogin(result.AccountName, steamId, result.RefreshToken);
    }

    /// <summary>Logs in with a refresh token and returns the account's SteamID.</summary>
    public async Task<ulong> LogOnAsync(string accountName, string refreshToken)
    {
        user.LogOn(new SteamUser.LogOnDetails
        {
            Username = accountName,
            AccessToken = refreshToken,
            ShouldRememberPassword = true,
        });
        await loggedOn.Task;
        return client.SteamID?.ConvertToUInt64() ?? 0;
    }

    /// <summary>
    /// A short-lived token for Steam's website, for the account logged in. Never stored.
    /// </summary>
    public async Task<string> WebTokenAsync(string refreshToken)
    {
        try
        {
            var tokens = await client.Authentication.GenerateAccessTokenForAppAsync(client.SteamID!, refreshToken, allowRenewal: false);
            return tokens.AccessToken;
        }
        catch (AuthenticationException e)
        {
            throw new SteamFailure(Failure.Types.Kind.LoginExpired, $"Steam gave no access to its website: {e.Result}");
        }
    }

    public void Disconnect() => client.Disconnect();

    /// <summary>
    /// Whether the account plays a game in another session. Steam reports the playing state
    /// right after login; without a report in time, nothing is playing.
    /// </summary>
    public async Task<bool> PlayingElsewhereAsync(TimeSpan wait)
    {
        var first = await Task.WhenAny(playingState.Task, Task.Delay(wait));
        return first == playingState.Task && playingState.Task.Result;
    }

    /// <summary>Asks the CS2 Game Coordinator for the full info of one match, which includes its demo URL.</summary>
    public async Task<CMsgGCCStrike15_v2_MatchList> RequestMatchInfoAsync(ShareCode code, TimeSpan timeout)
    {
        using var cts = new CancellationTokenSource(timeout);
        try
        {
            await HelloAsync(cts.Token);
            matchList = NewTcs<CMsgGCCStrike15_v2_MatchList>();
            var request = new ClientGCMsgProtobuf<CMsgGCCStrike15_v2_MatchListRequestFullGameInfo>(
                (uint)ECsgoGCMsg.k_EMsgGCCStrike15_v2_MatchListRequestFullGameInfo, GcProtobufModel.Instance);
            request.Body.matchid = code.MatchId;
            request.Body.outcomeid = code.OutcomeId;
            request.Body.token = code.Token;
            gameCoordinator.Send(request, Cs2AppId);
            return await matchList.Task.WaitAsync(cts.Token);
        }
        catch (OperationCanceledException)
        {
            throw new SteamFailure(Failure.Types.Kind.GameCoordinator, $"the Game Coordinator didn't answer within {timeout.TotalSeconds:0} s");
        }
        catch (InvalidOperationException e)
        {
            throw new SteamFailure(Failure.Types.Kind.GameCoordinator, e.Message);
        }
    }

    /// <summary>Appears as "playing CS2" and says hello until the Game Coordinator welcomes us; once per session.</summary>
    async Task HelloAsync(CancellationToken cancel)
    {
        if (helloDone)
        {
            return;
        }
        var playGame = new ClientMsgProtobuf<CMsgClientGamesPlayed>(EMsg.ClientGamesPlayed, SteamKitProtobuf.Model);
        playGame.Body.games_played.Add(new CMsgClientGamesPlayed.GamePlayed { game_id = new GameID(Cs2AppId) });
        client.Send(playGame);
        announced = true;

        // The GC may not be ready right away, so say hello until it welcomes us.
        var attempt = 0;
        while (!gcWelcome.Task.IsCompleted)
        {
            cancel.ThrowIfCancellationRequested();
            Console.Error.WriteLine($"sending hello to the Game Coordinator (attempt {++attempt})");
            var hello = new ClientGCMsgProtobuf<SteamKit2.GC.CSGO.Internal.CMsgClientHello>((uint)EGCBaseClientMsg.k_EMsgGCClientHello, GcProtobufModel.Instance);
            // The GC refuses an empty hello (logon fatal error 4). Same values as node-globaloffensive.
            hello.Body.version = clientVersion;
            hello.Body.client_session_need = 0;
            hello.Body.client_launcher = 0;
            hello.Body.steam_launcher = 0;
            gameCoordinator.Send(hello, Cs2AppId);
            await Task.WhenAny(gcWelcome.Task, Task.Delay(TimeSpan.FromSeconds(5), CancellationToken.None));
        }
        await gcWelcome.Task; // surfaces a refusal from the GC
        helloDone = true;
    }

    void OnLoggedOn(SteamUser.LoggedOnCallback callback)
    {
        var kind = callback.Result switch
        {
            EResult.OK => Failure.Types.Kind.Unspecified,
            // The refresh token was revoked or expired: the user logs in again.
            EResult.AccessDenied or EResult.InvalidPassword or EResult.Expired or EResult.Revoked or EResult.InvalidSignature
                => Failure.Types.Kind.LoginExpired,
            EResult.ServiceUnavailable or EResult.TryAnotherCM or EResult.Timeout => Failure.Types.Kind.SteamUnreachable,
            _ => Failure.Types.Kind.Other,
        };
        if (kind == Failure.Types.Kind.Unspecified)
        {
            loggedOn.TrySetResult();
        }
        else
        {
            loggedOn.TrySetException(new SteamFailure(kind, $"Steam login failed: {callback.Result} / {callback.ExtendedResult}"));
        }
    }

    void OnDisconnected(SteamClient.DisconnectedCallback callback)
    {
        var error = announced
            ? new SteamFailure(Failure.Types.Kind.PlayingElsewhere, "Steam ended the session: the account is playing elsewhere")
            : new SteamFailure(Failure.Types.Kind.SteamUnreachable, "disconnected from Steam");
        connected.TrySetException(error);
        loggedOn.TrySetException(error);
        gcWelcome.TrySetException(error);
        matchList.TrySetException(error);
    }

    void OnGcMessage(SteamGameCoordinator.MessageCallback callback)
    {
        Console.Error.WriteLine($"received GC message {callback.EMsg}");
        switch (callback.EMsg)
        {
            case (uint)EGCBaseClientMsg.k_EMsgGCClientWelcome:
                gcWelcome.TrySetResult();
                break;
            case (uint)ECsgoGCMsg.k_EMsgGCCStrike15_v2_MatchList:
                var msg = new ClientGCMsgProtobuf<CMsgGCCStrike15_v2_MatchList>(callback.Message, GcProtobufModel.Instance);
                matchList.TrySetResult(msg.Body);
                break;
            case (uint)ECsgoGCMsg.k_EMsgGCCStrike15_v2_ClientLogonFatalError:
                var fatal = new ClientGCMsgProtobuf<CMsgGCCStrike15_v2_ClientLogonFatalError>(callback.Message, GcProtobufModel.Instance);
                var error = new InvalidOperationException(
                    $"Game Coordinator refused the session: error {fatal.Body.errorcode}, \"{fatal.Body.message}\" (country {fatal.Body.country})");
                gcWelcome.TrySetException(error);
                matchList.TrySetException(error);
                break;
        }
    }

    static TaskCompletionSource NewTcs() => new(TaskCreationOptions.RunContinuationsAsynchronously);
    static TaskCompletionSource<T> NewTcs<T>() => new(TaskCreationOptions.RunContinuationsAsynchronously);

    public void Dispose()
    {
        if (client.IsConnected)
        {
            user.LogOff();
            client.Disconnect();
        }
        stop.Cancel();
        callbackLoop.Wait(TimeSpan.FromSeconds(2));
        stop.Dispose();
    }
}
