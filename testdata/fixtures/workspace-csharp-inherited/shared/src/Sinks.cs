namespace Shop.Sinks;

public interface ISink
{
    void Put(object key, object value, object extra = null);
    void Put(string key, int value, bool flush = false);
    void Put(string key, int value, string tag = "");
}

// Two bases on one level: IExact fits a string better than ILoose.
public interface ILoose { void Send(object message); }
public interface IExact { void Send(string message); }
public interface IBoth : ILoose, IExact { }
