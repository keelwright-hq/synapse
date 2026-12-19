namespace Contracts.Audit;

public interface IAuditClient
{
    void Write(string entry);
}
