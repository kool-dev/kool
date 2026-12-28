// A small launcher keeps the parent's RSS below the programs being measured.
#include <fcntl.h>
#include <stdio.h>
#include <sys/resource.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

static double now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000.0 + t.tv_nsec / 1e6;
}

int main(int argc, char **argv) {
    if (argc < 4) return 1;
    int sink = open("/dev/null", O_WRONLY);
    if (sink < 0) return 1;
    for (int i = -6; i < 102; ++i) {
        for (int j = 0; j < 2; ++j) {
            int index = (i + 6 + j) % 2;
            double start = now_ms();
            pid_t pid = fork();
            if (pid < 0) return 1;
            if (pid == 0) {
                char *path = argv[index + 1];
                argv[2] = "kool";
                if (dup2(sink, STDOUT_FILENO) < 0) _exit(1);
                execv(path, argv + 2);
                _exit(127);
            }
            int status;
            struct rusage usage;
            if (wait4(pid, &status, 0, &usage) < 0 || status != 0) return 2;
            if (i >= 0) printf("%d %.6f %ld\n", index, now_ms() - start, usage.ru_maxrss);
        }
    }
    return 0;
}
